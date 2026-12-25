//go:build !windows

package config

import (
	"os"
	"syscall"
)

// errLockHeld is what tryLock returns while another process has the lock.
const errLockHeld = syscall.EWOULDBLOCK

func tryLock(f *os.File) error {
	return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
}
