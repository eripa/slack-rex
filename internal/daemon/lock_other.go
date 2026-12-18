//go:build !unix

package daemon

import "errors"

// ErrAlreadyRunning is returned when another slack-rex daemon instance already holds the lock.
var ErrAlreadyRunning = errors.New("another slack-rex daemon is already running")

type instanceLock struct{}

func acquireInstanceLock(string) (*instanceLock, error) { return &instanceLock{}, nil }
func (*instanceLock) Release()                          {}
