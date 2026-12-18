package rpc

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"
)

// Handler handles a single unary RPC method call and returns a JSON-marshalable result.
type Handler func(ctx context.Context, method string, params json.RawMessage) (any, error)

// Server serves JSON-RPC and live event subscriptions over a Unix domain socket.
type Server struct {
	socketPath string
	handler    Handler
	ln         net.Listener

	subMu sync.Mutex
	subs  map[chan Event]struct{}
}

// NewServer creates a Unix-socket RPC server.
func NewServer(socketPath string, handler Handler) *Server {
	return &Server{
		socketPath: socketPath,
		handler:    handler,
		subs:       make(map[chan Event]struct{}),
	}
}

// Broadcast pushes a live event to all subscribed clients (non-blocking per slow subscriber).
func (s *Server) Broadcast(ev Event) {
	s.subMu.Lock()
	defer s.subMu.Unlock()
	for ch := range s.subs {
		select {
		case ch <- ev:
		default:
		}
	}
}

// SubscriberCount returns the number of currently connected event subscribers.
func (s *Server) SubscriberCount() int {
	s.subMu.Lock()
	defer s.subMu.Unlock()
	return len(s.subs)
}

func (s *Server) addSub() chan Event {
	ch := make(chan Event, 128)
	s.subMu.Lock()
	s.subs[ch] = struct{}{}
	s.subMu.Unlock()
	return ch
}

func (s *Server) removeSub(ch chan Event) {
	s.subMu.Lock()
	delete(s.subs, ch)
	s.subMu.Unlock()
}

// Serve binds the Unix socket and accepts connections until ctx is cancelled.
func (s *Server) Serve(ctx context.Context) error {
	if err := os.MkdirAll(filepath.Dir(s.socketPath), 0o700); err != nil {
		return err
	}
	_ = os.Remove(s.socketPath)

	ln, err := net.Listen("unix", s.socketPath)
	if err != nil {
		return fmt.Errorf("listen unix %s: %w", s.socketPath, err)
	}
	_ = os.Chmod(s.socketPath, 0o600)
	s.ln = ln

	go func() {
		<-ctx.Done()
		_ = ln.Close()
		_ = os.Remove(s.socketPath)
	}()

	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return nil
			}
			continue
		}
		go s.handleConn(ctx, conn)
	}
}

// ServeConn serves a single pre-connected stream (useful for tests).
func (s *Server) ServeConn(ctx context.Context, conn net.Conn) {
	s.handleConn(ctx, conn)
}

func (s *Server) handleConn(ctx context.Context, conn net.Conn) {
	defer conn.Close()
	scanner := bufio.NewScanner(conn)
	scanner.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)
	enc := json.NewEncoder(conn)

	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		var req Request
		if err := json.Unmarshal(line, &req); err != nil {
			_ = enc.Encode(Response{OK: false, Error: "invalid request json"})
			continue
		}
		if req.Method == "subscribe" {
			s.streamEvents(ctx, conn, enc)
			return
		}

		res, err := s.handler(ctx, req.Method, req.Params)
		if err != nil {
			_ = enc.Encode(Response{OK: false, Error: err.Error()})
			continue
		}
		var raw json.RawMessage
		if res != nil {
			b, merr := json.Marshal(res)
			if merr != nil {
				_ = enc.Encode(Response{OK: false, Error: merr.Error()})
				continue
			}
			raw = b
		}
		_ = enc.Encode(Response{OK: true, Result: raw})
	}
}

func (s *Server) streamEvents(ctx context.Context, conn net.Conn, enc *json.Encoder) {
	ch := s.addSub()
	defer s.removeSub(ch)

	// Acknowledge subscription.
	if err := enc.Encode(Response{OK: true}); err != nil {
		return
	}

	// Detect client disconnect cleanly.
	done := make(chan struct{})
	go func() {
		buf := make([]byte, 1)
		_, _ = conn.Read(buf)
		close(done)
	}()

	for {
		select {
		case <-ctx.Done():
			return
		case <-done:
			return
		case ev := <-ch:
			if err := enc.Encode(ev); err != nil {
				return
			}
		}
	}
}
