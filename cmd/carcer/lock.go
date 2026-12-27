package main

import (
	"fmt"
	"os"
	"syscall"
)

// lock keeps a second carcer from starting: it would take the VMs of the first
// for leftovers and destroy them. The kernel lets go when the process ends,
// however it ends.
func lock(path string) (unlock func(), err error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("another carcer is already serving (%s): %w", path, err)
	}
	return func() { _ = f.Close() }, nil
}
