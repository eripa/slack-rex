package store

import (
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/kvkenyon/slack-rex/internal/embed"
)

// SearchFilter represents structured Slack-style filters extracted from a search query.
type SearchFilter struct {
	Text      string // remaining free-text search terms
	InChannel string // in:#channel or in:channel
	FromUser  string // from:@user or from:user
	OnlyFiles bool   // has:file / has:image
	OnlyLinks bool   // has:link
	IsThread  bool   // is:thread
}

// ParseSearchQuery extracts Slack-style inline filters (in:, from:, has:, is:) from a raw query.
func ParseSearchQuery(raw string) SearchFilter {
	var f SearchFilter
	var terms []string
	for _, tok := range strings.Fields(raw) {
		low := strings.ToLower(tok)
		switch {
		case strings.HasPrefix(low, "in:") && len(tok) > 3:
			f.InChannel = strings.TrimLeft(tok[3:], "#@")
		case strings.HasPrefix(low, "from:") && len(tok) > 5:
			f.FromUser = strings.TrimLeft(tok[5:], "@")
		case low == "has:file" || low == "has:files" || low == "has:image" || low == "has:attachment":
			f.OnlyFiles = true
		case low == "has:link" || low == "has:url":
			f.OnlyLinks = true
		case low == "is:thread" || low == "in:thread":
			f.IsThread = true
		default:
			terms = append(terms, tok)
		}
	}
	f.Text = strings.Join(terms, " ")
	return f
}

// MessageEmbedding stores a normalized vector embedding for one cached Slack message.
type MessageEmbedding struct {
	TeamID    string
	ChannelID string
	TS        string
	Vector    []float32
}

// buildFTSQuery converts user free text into a safe, multi-token FTS5 prefix query
// (e.g. `terminal browser` -> `"terminal"* "browser"*`) so non-adjacent words and partial prefixes match.
func buildFTSQuery(text string) string {
	// Split on non-letter/non-digit characters so punctuation like `-` or `/` never triggers FTS5 syntax errors.
	tokens := strings.FieldsFunc(text, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_'
	})
	if len(tokens) == 0 {
		return ""
	}
	parts := make([]string, 0, len(tokens))
	for _, tok := range tokens {
		if tok == "" {
			continue
		}
		safe := strings.ReplaceAll(tok, `"`, `""`)
		if len([]rune(safe)) >= 2 {
			parts = append(parts, `"`+safe+`"*`)
		} else {
			parts = append(parts, `"`+safe+`"`)
		}
	}
	return strings.Join(parts, " ")
}

// HydrateChannelNames fills Message.ChannelName using cached channel display names.
func (s *Store) HydrateChannelNames(teamID string, msgs []Message) {
	if len(msgs) == 0 {
		return
	}
	chans, err := s.ListChannels(teamID)
	if err != nil {
		return
	}
	byKey := make(map[string]string, len(chans))
	byID := make(map[string]string, len(chans))
	for _, c := range chans {
		if c.DisplayName != "" {
			byKey[c.TeamID+"/"+c.ID] = c.DisplayName
			byID[c.ID] = c.DisplayName
		}
	}
	for i := range msgs {
		if msgs[i].ChannelName != "" {
			continue
		}
		if name, ok := byKey[msgs[i].TeamID+"/"+msgs[i].ChannelID]; ok {
			msgs[i].ChannelName = name
		} else if name, ok := byID[msgs[i].ChannelID]; ok {
			msgs[i].ChannelName = name
		}
	}
}

func (s *Store) messageMatchesFilter(m Message, f SearchFilter) bool {
	if f.InChannel != "" {
		want := strings.ToLower(f.InChannel)
		chName := strings.ToLower(strings.TrimLeft(m.ChannelName, "#@"))
		chID := strings.ToLower(m.ChannelID)
		if chID != want && !strings.Contains(chName, want) {
			return false
		}
	}
	if f.FromUser != "" {
		want := strings.ToLower(f.FromUser)
		a := strings.ToLower(m.AuthorName)
		u := strings.ToLower(m.Username)
		id := strings.ToLower(m.UserID)
		if id != want && !strings.Contains(a, want) && !strings.Contains(u, want) {
			return false
		}
	}
	if f.OnlyFiles && len(m.Files) == 0 {
		return false
	}
	if f.OnlyLinks && !strings.Contains(m.Text, "http://") && !strings.Contains(m.Text, "https://") {
		return false
	}
	if f.IsThread && m.ThreadTS == "" && m.ReplyCount == 0 {
		return false
	}
	return true
}

// matchingChannelIDs resolves channel IDs matching an `in:<chan>` filter.
func (s *Store) matchingChannelIDs(teamID, want string) ([]string, map[string]string) {
	chans, _ := s.ListChannels(teamID)
	nameByKey := make(map[string]string, len(chans))
	for _, c := range chans {
		if c.DisplayName != "" {
			nameByKey[c.TeamID+"/"+c.ID] = c.DisplayName
		}
	}
	if want == "" {
		return nil, nameByKey
	}
	wantLow := strings.ToLower(want)
	var ids []string
	seen := make(map[string]bool)
	for _, c := range chans {
		chName := strings.ToLower(strings.TrimLeft(c.DisplayName, "#@"))
		chID := strings.ToLower(c.ID)
		if chID == wantLow || strings.Contains(chName, wantLow) {
			if !seen[c.ID] {
				seen[c.ID] = true
				ids = append(ids, c.ID)
			}
		}
	}
	return ids, nameByKey
}

// SearchLocal runs smart tokenized FTS5 prefix search (with BM25 ranking + inline in:/from:/has:/is: filters).
// Structured filters are pushed down into SQL before LIMIT so filtered queries never miss deeper matches.
func (s *Store) SearchLocal(teamID, rawQuery string, limit int) ([]Message, error) {
	if limit <= 0 {
		limit = 30
	}
	filter := ParseSearchQuery(rawQuery)
	ftsQuery := buildFTSQuery(filter.Text)
	hasStructured := filter.InChannel != "" || filter.FromUser != "" || filter.OnlyFiles || filter.OnlyLinks || filter.IsThread
	if ftsQuery == "" && !hasStructured {
		return nil, nil
	}

	var matchedChanIDs []string
	var chanNameByKey map[string]string
	if filter.InChannel != "" {
		matchedChanIDs, chanNameByKey = s.matchingChannelIDs(teamID, filter.InChannel)
		if len(matchedChanIDs) == 0 {
			return nil, nil
		}
	}

	var sqlStr string
	var args []any
	if ftsQuery != "" {
		sqlStr = `
			SELECT m.team_id, m.channel_id, m.ts, m.thread_ts, m.user_id, m.bot_id, m.username, m.text, m.subtype,
			       m.edited_ts, m.reply_count, m.latest_reply, m.reactions_json, m.files_json, m.attachments_json, m.blocks_json, m.created_at,
			       COALESCE(u.display_name, ''), COALESCE(u.real_name, ''), COALESCE(u.name, ''),
			       COALESCE(NULLIF(m.avatar_url, ''), u.avatar_url, '')
			FROM messages_fts f
			JOIN messages m ON m.team_id = f.team_id AND m.channel_id = f.channel_id AND m.ts = f.ts
			LEFT JOIN users u ON u.team_id = m.team_id AND u.id = m.user_id
			WHERE messages_fts MATCH ?
		`
		args = append(args, ftsQuery)
	} else {
		// Filter-only query (e.g. `from:@tyler` or `in:#eng has:file`).
		sqlStr = `
			SELECT m.team_id, m.channel_id, m.ts, m.thread_ts, m.user_id, m.bot_id, m.username, m.text, m.subtype,
			       m.edited_ts, m.reply_count, m.latest_reply, m.reactions_json, m.files_json, m.attachments_json, m.blocks_json, m.created_at,
			       COALESCE(u.display_name, ''), COALESCE(u.real_name, ''), COALESCE(u.name, ''),
			       COALESCE(NULLIF(m.avatar_url, ''), u.avatar_url, '')
			FROM messages m
			LEFT JOIN users u ON u.team_id = m.team_id AND u.id = m.user_id
			WHERE 1=1
		`
	}

	if teamID != "" {
		sqlStr += ` AND m.team_id = ?`
		args = append(args, teamID)
	}
	if len(matchedChanIDs) > 0 {
		placeholders := make([]string, len(matchedChanIDs))
		for i, cid := range matchedChanIDs {
			placeholders[i] = "?"
			args = append(args, cid)
		}
		sqlStr += ` AND m.channel_id IN (` + strings.Join(placeholders, ",") + `)`
	}
	if filter.FromUser != "" {
		wantLow := strings.ToLower(filter.FromUser)
		likePat := "%" + wantLow + "%"
		sqlStr += ` AND (LOWER(m.user_id) = ? OR LOWER(COALESCE(u.display_name, '')) LIKE ? OR LOWER(COALESCE(u.real_name, '')) LIKE ? OR LOWER(COALESCE(u.name, '')) LIKE ? OR LOWER(m.username) LIKE ?)`
		args = append(args, wantLow, likePat, likePat, likePat, likePat)
	}
	if filter.OnlyFiles {
		sqlStr += ` AND m.files_json != '' AND m.files_json != '[]' AND m.files_json != 'null'`
	}
	if filter.OnlyLinks {
		sqlStr += ` AND (m.text LIKE '%http://%' OR m.text LIKE '%https://%')`
	}
	if filter.IsThread {
		sqlStr += ` AND (m.thread_ts != '' OR m.reply_count > 0)`
	}

	if ftsQuery != "" {
		sqlStr += ` ORDER BY bm25(messages_fts), m.ts DESC LIMIT ?`
	} else {
		sqlStr += ` ORDER BY m.ts DESC LIMIT ?`
	}
	args = append(args, limit)

	rows, err := s.db.Query(sqlStr, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	msgs, err := scanMessages(rows)
	if err != nil {
		return nil, err
	}
	if chanNameByKey != nil {
		for i := range msgs {
			if name, ok := chanNameByKey[msgs[i].TeamID+"/"+msgs[i].ChannelID]; ok {
				msgs[i].ChannelName = name
			}
		}
	} else {
		s.HydrateChannelNames(teamID, msgs)
	}

	out := make([]Message, 0, len(msgs))
	for _, m := range msgs {
		if hasStructured && !s.messageMatchesFilter(m, filter) {
			continue
		}
		m.MatchSource = "lexical"
		out = append(out, m)
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

// UpsertEmbeddings saves a batch of normalized vector embeddings into SQLite.
func (s *Store) UpsertEmbeddings(model string, items []MessageEmbedding) error {
	if model == "" || len(items) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	stmt, err := tx.Prepare(`
		INSERT INTO message_embeddings(team_id, channel_id, ts, model, dims, vector, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(team_id, channel_id, ts) DO UPDATE SET
			model=excluded.model,
			dims=excluded.dims,
			vector=excluded.vector,
			updated_at=excluded.updated_at
	`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	now := time.Now().Unix()
	for _, it := range items {
		if it.TeamID == "" || it.ChannelID == "" || it.TS == "" || len(it.Vector) == 0 {
			continue
		}
		blob := embed.EncodeVector(it.Vector)
		if _, err := stmt.Exec(it.TeamID, it.ChannelID, it.TS, model, len(it.Vector), blob, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// MessagesNeedingEmbeddings returns recent cached messages not yet indexed for `model`.
func (s *Store) MessagesNeedingEmbeddings(teamID, model string, limit int) ([]Message, error) {
	if limit <= 0 {
		limit = 25
	}
	sqlStr := `
		SELECT m.team_id, m.channel_id, m.ts, m.thread_ts, m.user_id, m.bot_id, m.username, m.text, m.subtype,
		       m.edited_ts, m.reply_count, m.latest_reply, m.reactions_json, m.files_json, m.attachments_json, m.blocks_json, m.created_at,
		       COALESCE(u.display_name, ''), COALESCE(u.real_name, ''), COALESCE(u.name, ''),
		       COALESCE(NULLIF(m.avatar_url, ''), u.avatar_url, '')
		FROM messages m
		LEFT JOIN users u ON u.team_id = m.team_id AND u.id = m.user_id
		LEFT JOIN message_embeddings e
			ON e.team_id = m.team_id AND e.channel_id = m.channel_id AND e.ts = m.ts AND e.model = ?
		WHERE e.ts IS NULL AND length(trim(m.text)) >= 4
	`
	args := []any{model}
	if teamID != "" {
		sqlStr += ` AND m.team_id = ?`
		args = append(args, teamID)
	}
	sqlStr += ` ORDER BY m.ts DESC LIMIT ?`
	args = append(args, limit)

	rows, err := s.db.Query(sqlStr, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	msgs, err := scanMessages(rows)
	if err != nil {
		return nil, err
	}
	s.HydrateChannelNames(teamID, msgs)
	return msgs, nil
}

// EmbeddingStats returns how many non-empty messages are indexed for `model` vs total indexable messages.
func (s *Store) EmbeddingStats(teamID, model string) (indexed int, total int, err error) {
	if teamID != "" {
		_ = s.db.QueryRow(`SELECT COUNT(*) FROM messages WHERE team_id = ? AND length(trim(text)) >= 4`, teamID).Scan(&total)
		if model != "" {
			_ = s.db.QueryRow(`SELECT COUNT(*) FROM message_embeddings WHERE team_id = ? AND model = ?`, teamID, model).Scan(&indexed)
		}
		return indexed, total, nil
	}
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM messages WHERE length(trim(text)) >= 4`).Scan(&total)
	if model != "" {
		_ = s.db.QueryRow(`SELECT COUNT(*) FROM message_embeddings WHERE model = ?`, model).Scan(&indexed)
	}
	return indexed, total, nil
}

// SearchSemantic performs exact cosine similarity search over stored embeddings for `model`,
// honoring any inline filters (in:/from:/has:/is:) in rawQuery.
func (s *Store) SearchSemantic(teamID string, queryVec []float32, model, rawQuery string, limit int) ([]Message, error) {
	if len(queryVec) == 0 || model == "" {
		return nil, nil
	}
	if limit <= 0 {
		limit = 30
	}
	filter := ParseSearchQuery(rawQuery)
	hasStructured := filter.InChannel != "" || filter.FromUser != "" || filter.OnlyFiles || filter.OnlyLinks || filter.IsThread

	// Pre-resolve channel names and optional in:#channel allowlist BEFORE opening the
	// embeddings cursor (SQLite uses a single pooled connection, so nested queries deadlock).
	matchedChanIDs, chanNameByKey := s.matchingChannelIDs(teamID, filter.InChannel)
	var allowedChans map[string]bool
	if filter.InChannel != "" {
		if len(matchedChanIDs) == 0 {
			return nil, nil
		}
		allowedChans = make(map[string]bool, len(matchedChanIDs))
		for _, cid := range matchedChanIDs {
			allowedChans[cid] = true
		}
	}

	sqlStr := `
		SELECT team_id, channel_id, ts, vector
		FROM message_embeddings
		WHERE model = ? AND dims = ?
	`
	args := []any{model, len(queryVec)}
	if teamID != "" {
		sqlStr += ` AND team_id = ?`
		args = append(args, teamID)
	}
	rows, err := s.db.Query(sqlStr, args...)
	if err != nil {
		return nil, err
	}

	type scoredKey struct {
		teamID    string
		channelID string
		ts        string
		score     float32
	}
	var scored []scoredKey
	for rows.Next() {
		var tid, cid, ts string
		var blob []byte
		if err := rows.Scan(&tid, &cid, &ts, &blob); err != nil {
			_ = rows.Close()
			return nil, err
		}
		if allowedChans != nil && !allowedChans[cid] {
			continue
		}
		vec := embed.DecodeVector(blob)
		sim := embed.CosineSimilarity(queryVec, vec)
		if sim > 0.15 {
			scored = append(scored, scoredKey{teamID: tid, channelID: cid, ts: ts, score: sim})
		}
	}
	_ = rows.Close()
	if len(scored) == 0 {
		return nil, nil
	}

	sort.Slice(scored, func(i, j int) bool {
		if scored[i].score != scored[j].score {
			return scored[i].score > scored[j].score
		}
		return scored[i].ts > scored[j].ts
	})

	// Iterate through ranked candidates without prematurely truncating before structured filters run.
	var out []Message
	for _, sk := range scored {
		r, err := s.db.Query(`
			SELECT m.team_id, m.channel_id, m.ts, m.thread_ts, m.user_id, m.bot_id, m.username, m.text, m.subtype,
			       m.edited_ts, m.reply_count, m.latest_reply, m.reactions_json, m.files_json, m.attachments_json, m.blocks_json, m.created_at,
			       COALESCE(u.display_name, ''), COALESCE(u.real_name, ''), COALESCE(u.name, ''),
			       COALESCE(NULLIF(m.avatar_url, ''), u.avatar_url, '')
			FROM messages m
			LEFT JOIN users u ON u.team_id = m.team_id AND u.id = m.user_id
			WHERE m.team_id = ? AND m.channel_id = ? AND m.ts = ?
			LIMIT 1
		`, sk.teamID, sk.channelID, sk.ts)
		if err != nil {
			continue
		}
		msgs, serr := scanMessages(r)
		_ = r.Close()
		if serr != nil || len(msgs) == 0 {
			continue
		}
		m := msgs[0]
		if name, ok := chanNameByKey[m.TeamID+"/"+m.ChannelID]; ok {
			m.ChannelName = name
		}
		if hasStructured && !s.messageMatchesFilter(m, filter) {
			continue
		}
		m.SearchScore = float64(sk.score)
		m.MatchSource = "semantic"
		out = append(out, m)
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}
