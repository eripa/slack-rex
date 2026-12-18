package slack

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
	"github.com/kvkenyon/slack-rex/internal/store"
)

// StreamEvent represents a normalized real-time Slack event delivered by the WebSocket.
type StreamEvent struct {
	TeamID    string         `json:"team_id"`
	Type      string         `json:"type"` // message | message_changed | message_deleted | reaction_added | reaction_removed | marked | typing | connected | auth_error
	ChannelID string         `json:"channel_id,omitempty"`
	TS        string         `json:"ts,omitempty"`
	UserID    string         `json:"user_id,omitempty"`
	Emoji     string         `json:"emoji,omitempty"`
	Message   *store.Message `json:"message,omitempty"`
	Error     string         `json:"error,omitempty"`
}

// Stream maintains a resilient WebSocket connection to a single Slack workspace.
type Stream struct {
	client *Client
	onEv   func(StreamEvent)
	onSync func(context.Context)
	pingID atomic.Int64
}

// NewStream creates a real-time Slack stream handler for a workspace.
func NewStream(client *Client, onEvent func(StreamEvent), onReconnectSync func(context.Context)) *Stream {
	return &Stream{
		client: client,
		onEv:   onEvent,
		onSync: onReconnectSync,
	}
}

// Run blocks until ctx is cancelled, automatically reconnecting with exponential backoff.
func (s *Stream) Run(ctx context.Context) {
	backoff := 2 * time.Second
	const maxBackoff = 60 * time.Second

	for {
		if ctx.Err() != nil {
			return
		}
		err := s.connectOnce(ctx)
		if ctx.Err() != nil {
			return
		}
		if errors.Is(err, ErrAuthExpired) {
			s.emit(StreamEvent{
				TeamID: s.client.TeamID(),
				Type:   "auth_error",
				Error:  err.Error(),
			})
			backoff = 30 * time.Second
		} else {
			if backoff < maxBackoff {
				backoff *= 2
				if backoff > maxBackoff {
					backoff = maxBackoff
				}
			}
		}

		t := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
	}
}

func (s *Stream) connectOnce(ctx context.Context) error {
	wsURL, err := s.client.GetWebSocketURL(ctx)
	if err != nil {
		return err
	}
	headers := http.Header{}
	headers.Set("Cookie", "d="+url.QueryEscape(s.client.Cookie()))
	headers.Set("Origin", "https://app.slack.com")
	headers.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Slack/4.41.0 Chrome/130.0.0.0 Safari/537.36")

	dialer := websocket.Dialer{
		HandshakeTimeout: 15 * time.Second,
	}
	conn, _, err := dialer.DialContext(ctx, wsURL, headers)
	if err != nil {
		return fmt.Errorf("ws dial: %w", err)
	}
	defer conn.Close()

	// Close the socket promptly when context is cancelled.
	go func() {
		<-ctx.Done()
		_ = conn.Close()
	}()

	// Periodic ping keepalive.
	pingDone := make(chan struct{})
	go func() {
		ticker := time.NewTicker(25 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-pingDone:
				return
			case <-ctx.Done():
				return
			case <-ticker.C:
				id := s.pingID.Add(1)
				_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
				if err := conn.WriteJSON(map[string]any{"id": id, "type": "ping", "time": time.Now().Unix()}); err != nil {
					_ = conn.Close()
					return
				}
			}
		}
	}()
	defer close(pingDone)

	for {
		_ = conn.SetReadDeadline(time.Now().Add(70 * time.Second))
		_, payload, err := conn.ReadMessage()
		if err != nil {
			return err
		}
		s.handleRawFrame(ctx, payload)
	}
}

func (s *Stream) handleRawFrame(ctx context.Context, payload []byte) {
	var envelope struct {
		Type        string          `json:"type"`
		Subtype     string          `json:"subtype"`
		Channel     string          `json:"channel"`
		TS          string          `json:"ts"`
		ThreadTS    string          `json:"thread_ts"`
		User        string          `json:"user"`
		BotID       string          `json:"bot_id"`
		Username    string          `json:"username"`
		UserProfile *rawUserProfile `json:"user_profile"`
		Icons       *rawIcons       `json:"icons"`
		BotProfile  *struct {
			Name  string    `json:"name"`
			Icons *rawIcons `json:"icons"`
		} `json:"bot_profile"`
		Text      string          `json:"text"`
		Reaction  string          `json:"reaction"`
		DeletedTS string          `json:"deleted_ts"`
		Message   json.RawMessage `json:"message"`
		Item      struct {
			Type    string `json:"type"`
			Channel string `json:"channel"`
			TS      string `json:"ts"`
		} `json:"item"`
		Files       []store.FileAttachment `json:"files"`
		Attachments []store.Attachment     `json:"attachments"`
		Blocks      []json.RawMessage      `json:"blocks"`
	}
	if err := json.Unmarshal(payload, &envelope); err != nil {
		return
	}

	teamID := s.client.TeamID()
	switch envelope.Type {
	case "hello":
		s.emit(StreamEvent{TeamID: teamID, Type: "connected"})
		if s.onSync != nil {
			go s.onSync(ctx)
		}

	case "message":
		switch envelope.Subtype {
		case "message_changed":
			var inner rawMessage
			if err := json.Unmarshal(envelope.Message, &inner); err == nil && inner.TS != "" {
				msg := convertRawMessage(teamID, envelope.Channel, inner)
				s.emit(StreamEvent{
					TeamID:    teamID,
					Type:      "message_changed",
					ChannelID: envelope.Channel,
					TS:        msg.TS,
					Message:   &msg,
				})
			}
		case "message_deleted":
			ts := envelope.DeletedTS
			if ts == "" {
				ts = envelope.TS
			}
			s.emit(StreamEvent{
				TeamID:    teamID,
				Type:      "message_deleted",
				ChannelID: envelope.Channel,
				TS:        ts,
			})
		default:
			if envelope.TS == "" {
				return
			}
			username := envelope.Username
			if username == "" && envelope.BotProfile != nil && envelope.BotProfile.Name != "" {
				username = envelope.BotProfile.Name
			}
			if username == "" && envelope.UserProfile != nil {
				username = envelope.UserProfile.bestName()
			}
			avatarURL := envelope.Icons.bestURL()
			if avatarURL == "" && envelope.BotProfile != nil {
				avatarURL = envelope.BotProfile.Icons.bestURL()
			}
			if avatarURL == "" && envelope.UserProfile != nil {
				avatarURL = envelope.UserProfile.bestAvatar()
			}
			msg := store.Message{
				TeamID:      teamID,
				ChannelID:   envelope.Channel,
				TS:          envelope.TS,
				ThreadTS:    envelope.ThreadTS,
				UserID:      envelope.User,
				BotID:       envelope.BotID,
				Username:    username,
				AvatarURL:   avatarURL,
				Text:        envelope.Text,
				Subtype:     envelope.Subtype,
				Files:       envelope.Files,
				Attachments: envelope.Attachments,
				Blocks:      envelope.Blocks,
				CreatedAt:   time.Now().Unix(),
			}
			s.emit(StreamEvent{
				TeamID:    teamID,
				Type:      "message",
				ChannelID: envelope.Channel,
				TS:        envelope.TS,
				UserID:    envelope.User,
				Message:   &msg,
			})
		}

	case "reaction_added", "reaction_removed":
		if envelope.Item.Type == "message" && envelope.Item.Channel != "" {
			s.emit(StreamEvent{
				TeamID:    teamID,
				Type:      envelope.Type,
				ChannelID: envelope.Item.Channel,
				TS:        envelope.Item.TS,
				UserID:    envelope.User,
				Emoji:     envelope.Reaction,
			})
		}

	case "channel_marked", "im_marked", "group_marked", "mpim_marked":
		s.emit(StreamEvent{
			TeamID:    teamID,
			Type:      "marked",
			ChannelID: envelope.Channel,
			TS:        envelope.TS,
		})

	case "user_typing":
		s.emit(StreamEvent{
			TeamID:    teamID,
			Type:      "typing",
			ChannelID: envelope.Channel,
			UserID:    envelope.User,
		})
	}
}

func (s *Stream) emit(ev StreamEvent) {
	if s.onEv != nil {
		s.onEv(ev)
	}
}
