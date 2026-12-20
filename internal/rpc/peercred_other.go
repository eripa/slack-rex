//go:build !linux && !darwin

package rpc

import "net"

func verifyPeerUID(_ net.Conn) error {
	return nil
}
