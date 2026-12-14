//go:build linux

package app

import (
	"errors"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// A FIFO named like a safe document must be refused without ever being opened,
// because opening a FIFO with no writer blocks forever.
func TestOpenSavedFileRefusesFIFOWithoutBlocking(t *testing.T) {
	t.Parallel()
	fifo := filepath.Join(t.TempDir(), "pipe.pdf")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skipf("mkfifo unavailable: %v", err)
	}
	backend := &fakeAttachmentBackend{}
	files := newDesktopAttachmentFilesWith(backend)
	files.markReady()

	done := make(chan error, 1)
	go func() { done <- files.OpenSavedFile(fifo) }()
	select {
	case err := <-done:
		if !errors.Is(err, errAttachmentNotRegularFile) {
			t.Fatalf("OpenSavedFile(fifo) = %v, want errAttachmentNotRegularFile", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("OpenSavedFile blocked opening a FIFO")
	}
	if len(backend.openedPaths) != 0 {
		t.Fatalf("backend.OpenPath called for FIFO: %v", backend.openedPaths)
	}
}
