//go:build darwin || linux || freebsd || openbsd || netbsd || dragonfly

package deploy

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

func lockBundleDirectory(base, dst string) (*os.File, error) {
	var lock *os.File
	var err error
	if base == dst {
		lock, err = os.Open(base)
	} else {
		lock, err = os.OpenFile(filepath.Join(base, "."+filepath.Base(dst)+".rhumb-build.lock"), os.O_CREATE|os.O_RDWR, 0600)
	}
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		lock.Close()
		return nil, fmt.Errorf("locking bundle %s: %w", dst, err)
	}
	return lock, nil
}
