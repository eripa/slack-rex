//go:build linux

package rpc

import (
	"fmt"
	"net"
	"os"

	"golang.org/x/sys/unix"
)

// verifyPeerUID ensures a Unix socket peer runs under the same effective UID.
func verifyPeerUID(conn net.Conn) error {
	uc, ok := conn.(*net.UnixConn)
	if !ok {
		return nil
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		return fmt.Errorf("peer cred syscall conn: %w", err)
	}
	var cred *unix.Ucred
	var sockErr error
	if err := raw.Control(func(fd uintptr) {
		cred, sockErr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
	}); err != nil {
		return fmt.Errorf("peer cred control: %w", err)
	}
	if sockErr != nil {
		return fmt.Errorf("SO_PEERCRED: %w", sockErr)
	}
	wantUID := uint32(os.Getuid())
	if cred.Uid != wantUID {
		return fmt.Errorf("rejecting peer uid %d (expected %d)", cred.Uid, wantUID)
	}
	return nil
}
