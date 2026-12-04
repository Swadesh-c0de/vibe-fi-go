// Package filelock serializes updates to files shared by Vibe-Fi processes.
package filelock

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

// Exclusive runs update with an exclusive advisory lock on a stable sidecar.
// Keep the sidecar after releasing the lock so every process uses the same inode.
func Exclusive(path string, update func() error) error {
	return withLock(path, os.O_CREATE|os.O_RDWR, syscall.LOCK_EX, update)
}

// Shared protects reads once a writer has created the sidecar. Legacy
// read-only directories can still be read before their first write.
func Shared(path string, read func() error) error {
	return withLock(path, os.O_RDONLY, syscall.LOCK_SH, read)
}

func withLock(path string, flags, mode int, action func() error) error {
	file, err := os.OpenFile(path, flags, 0600)
	if err != nil {
		if flags == os.O_RDONLY && os.IsNotExist(err) {
			return action()
		}
		return fmt.Errorf("open lock %s: %w", path, err)
	}
	defer file.Close()

	for {
		err = syscall.Flock(int(file.Fd()), mode)
		if !errors.Is(err, syscall.EINTR) {
			break
		}
	}
	if err != nil {
		return fmt.Errorf("lock %s: %w", path, err)
	}
	return action()
}
