package store

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// SyncStats summarizes rows merged from a cloud snapshot.
type SyncStats struct {
	Workspaces int `json:"workspaces"`
	Channels   int `json:"channels"`
	Users      int `json:"users"`
	Messages   int `json:"messages"`
	Drafts     int `json:"drafts"`
}

// SnapshotTo creates a self-contained, compacted, WAL-free SQLite copy at destPath
// using VACUUM INTO + atomic rename. Safe for iCloud Drive, Google Drive, and Dropbox.
func (s *Store) SnapshotTo(destPath string) error {
	if strings.TrimSpace(destPath) == "" {
		return fmt.Errorf("empty snapshot destination path")
	}
	dir := filepath.Dir(destPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create snapshot dir: %w", err)
	}
	tmpPath := filepath.Join(dir, fmt.Sprintf(".slack-rex-snapshot-%d.db.tmp", os.Getpid()))
	_ = os.Remove(tmpPath)
	defer os.Remove(tmpPath)

	// SQLite VACUUM INTO requires a literal/bound path that does not already exist.
	escaped := strings.ReplaceAll(tmpPath, "'", "''")
	if _, err := s.db.Exec(fmt.Sprintf(`VACUUM INTO '%s'`, escaped)); err != nil {
		return fmt.Errorf("sqlite vacuum into snapshot: %w", err)
	}
	_ = os.Chmod(tmpPath, 0o600)
	if err := os.Rename(tmpPath, destPath); err != nil {
		return fmt.Errorf("atomic replace snapshot: %w", err)
	}
	return nil
}

// ImportSnapshot safely merges rows from a cloud snapshot into the local SQLite database
// without overwriting newer local state or touching credentials.
func (s *Store) ImportSnapshot(srcPath string) (SyncStats, error) {
	if _, err := os.Stat(srcPath); err != nil {
		return SyncStats{}, err
	}
	// Copy to a local temp file first so cloud sync clients can't mutate it mid-attach.
	tmpFile, err := os.CreateTemp("", "slack-rex-import-*.db")
	if err != nil {
		return SyncStats{}, err
	}
	tmpPath := tmpFile.Name()
	defer os.Remove(tmpPath)

	src, err := os.Open(srcPath)
	if err != nil {
		_ = tmpFile.Close()
		return SyncStats{}, err
	}
	if _, err := io.Copy(tmpFile, src); err != nil {
		_ = src.Close()
		_ = tmpFile.Close()
		return SyncStats{}, err
	}
	_ = src.Close()
	if err := tmpFile.Close(); err != nil {
		return SyncStats{}, err
	}

	escaped := strings.ReplaceAll(tmpPath, "'", "''")
	if _, err := s.db.Exec(fmt.Sprintf(`ATTACH DATABASE '%s' AS snap`, escaped)); err != nil {
		return SyncStats{}, fmt.Errorf("attach snapshot: %w", err)
	}
	defer func() {
		_, _ = s.db.Exec(`DETACH DATABASE snap`)
	}()

	tx, err := s.db.Begin()
	if err != nil {
		return SyncStats{}, err
	}
	defer tx.Rollback()

	var stats SyncStats
	execCount := func(q string) (int, error) {
		res, err := tx.Exec(q)
		if err != nil {
			return 0, err
		}
		n, _ := res.RowsAffected()
		return int(n), nil
	}

	if stats.Workspaces, err = execCount(`
		INSERT OR IGNORE INTO main.workspaces(team_id, name, domain, user_id, user_name, updated_at)
		SELECT team_id, name, domain, user_id, user_name, updated_at FROM snap.workspaces
	`); err != nil {
		return SyncStats{}, fmt.Errorf("merge workspaces: %w", err)
	}
	if stats.Users, err = execCount(`
		INSERT OR IGNORE INTO main.users(team_id, id, name, real_name, display_name, title, status_text, status_emoji, avatar_url, is_bot, deleted, updated_at)
		SELECT team_id, id, name, real_name, display_name, title, status_text, status_emoji, avatar_url, is_bot, deleted, updated_at FROM snap.users
	`); err != nil {
		return SyncStats{}, fmt.Errorf("merge users: %w", err)
	}
	if stats.Channels, err = execCount(`
		INSERT OR IGNORE INTO main.channels(team_id, id, name, kind, is_private, is_member, is_muted, is_starred, dm_user_id, topic, purpose, last_read, latest_ts, unread_count, mention_count, updated_at)
		SELECT team_id, id, name, kind, is_private, is_member, is_muted, is_starred, dm_user_id, topic, purpose, last_read, latest_ts, unread_count, mention_count, updated_at FROM snap.channels
	`); err != nil {
		return SyncStats{}, fmt.Errorf("merge channels: %w", err)
	}
	if stats.Messages, err = execCount(`
		INSERT OR IGNORE INTO main.messages(team_id, channel_id, ts, thread_ts, user_id, bot_id, username, text, subtype, edited_ts, reply_count, latest_reply, reactions_json, files_json, attachments_json, blocks_json, avatar_url, created_at)
		SELECT team_id, channel_id, ts, thread_ts, user_id, bot_id, username, text, subtype, edited_ts, reply_count, latest_reply, reactions_json, files_json, attachments_json, blocks_json, avatar_url, created_at FROM snap.messages
	`); err != nil {
		return SyncStats{}, fmt.Errorf("merge messages: %w", err)
	}
	if stats.Messages > 0 {
		// Index newly merged messages in FTS5.
		_, _ = tx.Exec(`
			INSERT INTO main.messages_fts(team_id, channel_id, ts, text)
			SELECT m.team_id, m.channel_id, m.ts, m.text
			FROM main.messages m
			WHERE m.text != ''
			  AND NOT EXISTS (
				SELECT 1 FROM main.messages_fts f
				WHERE f.team_id = m.team_id AND f.channel_id = m.channel_id AND f.ts = m.ts
			  )
		`)
	}
	if stats.Drafts, err = execCount(`
		INSERT INTO main.drafts(team_id, channel_id, thread_ts, text, source, created_at, updated_at)
		SELECT team_id, channel_id, thread_ts, text, source, created_at, updated_at FROM snap.drafts WHERE true
		ON CONFLICT(team_id, channel_id, thread_ts) DO UPDATE SET
			text=excluded.text,
			source=excluded.source,
			updated_at=excluded.updated_at
		WHERE excluded.updated_at > main.drafts.updated_at
	`); err != nil {
		return SyncStats{}, fmt.Errorf("merge drafts: %w", err)
	}
	_, _ = tx.Exec(`
		INSERT OR IGNORE INTO main.emojis(team_id, name, url, alias_for)
		SELECT team_id, name, url, alias_for FROM snap.emojis
	`)

	if err := tx.Commit(); err != nil {
		return SyncStats{}, err
	}
	return stats, nil
}
