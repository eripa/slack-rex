//go:build unix

package rpc

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"
	"syscall"
)

var umaskMu sync.Mutex

// listenUnixRestricted binds a Unix domain socket with umask 0077 so the socket
// is never world- or group-accessible even briefly between bind and chmod.
func listenUnixRestricted(socketPath string) (net.Listener, error) {
	dir := filepath.Dir(socketPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return nil, fmt.Errorf("tighten socket dir permissions: %w", err)
	}
	_ = os.Remove(socketPath)

	umaskMu.Lock()
	old := syscall.Umask(0o077)
	ln, err := net.Listen("unix", socketPath)
	syscall.Umask(old)
	umaskMu.Unlock()
	if err != nil {
		return nil, fmt.Errorf("listen unix %s: %w", socketPath, err)
	}
	if err := os.Chmod(socketPath, 0o600); err != nil {
		_ = ln.Close()
		_ = os.Remove(socketPath)
		return nil, fmt.Errorf("chmod unix socket %s: %w", socketPath, err)
	}
	return ln, nil
}
