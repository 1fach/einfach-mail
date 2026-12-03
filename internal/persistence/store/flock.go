package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"golang.org/x/sys/unix"
)

// fileLock holds a Linux advisory flock(2) on an open lock file descriptor.
type fileLock struct {
	mu   sync.Mutex
	file *os.File
}

func lockFileShared(path string) (*fileLock, error) {
	return openAndFlock(path, unix.LOCK_SH|unix.LOCK_NB)
}

func lockFileExclusive(path string) (*fileLock, error) {
	return openAndFlock(path, unix.LOCK_EX|unix.LOCK_NB)
}

func openAndFlock(path string, how int) (*fileLock, error) {
	if err := ensurePrivateDir(filepath.Dir(path)); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, privateFilePerm)
	if err != nil {
		return nil, fmt.Errorf("open lock file: %w: %w", ErrUnavailable, err)
	}
	if err := file.Chmod(privateFilePerm); err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("chmod lock file: %w: %w", ErrUnavailable, err)
	}
	if err := flockNoIntr(int(file.Fd()), how); err != nil {
		_ = file.Close()
		return nil, mapFlockError(err)
	}
	return &fileLock{file: file}, nil
}

func (l *fileLock) tryUpgradeExclusive() error {
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.file == nil {
		return fmt.Errorf("upgrade closed lock: %w", ErrUnavailable)
	}
	if err := flockNoIntr(int(l.file.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		return mapFlockError(err)
	}
	return nil
}

func (l *fileLock) restoreShared() error {
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.file == nil {
		return fmt.Errorf("restore closed lock: %w", ErrUnavailable)
	}
	fd := int(l.file.Fd())
	if err := flockNoIntr(fd, unix.LOCK_UN); err != nil {
		return fmt.Errorf("unlock before restoring shared lock: %w: %w", ErrUnavailable, err)
	}
	if err := flockNoIntr(fd, unix.LOCK_SH|unix.LOCK_NB); err != nil {
		return mapFlockError(err)
	}
	return nil
}

func (l *fileLock) unlock() error {
	l.mu.Lock()
	file := l.file
	l.file = nil
	l.mu.Unlock()

	if file == nil {
		return nil
	}
	// Explicitly unlock before Close so a forked child that briefly inherits the
	// descriptor cannot keep holding the flock after this caller releases it.
	unlockErr := flockNoIntr(int(file.Fd()), unix.LOCK_UN)
	closeErr := file.Close()
	if unlockErr != nil {
		return fmt.Errorf("unlock file: %w: %w", ErrUnavailable, unlockErr)
	}
	if closeErr != nil {
		return fmt.Errorf("close lock file: %w: %w", ErrUnavailable, closeErr)
	}
	return nil
}

func flockNoIntr(fd int, how int) error {
	for {
		err := unix.Flock(fd, how)
		if !errors.Is(err, unix.EINTR) {
			return err
		}
	}
}

func mapFlockError(err error) error {
	if errors.Is(err, unix.EWOULDBLOCK) || errors.Is(err, unix.EAGAIN) {
		return ErrInUse
	}
	return fmt.Errorf("flock failed: %w: %w", ErrUnavailable, err)
}
