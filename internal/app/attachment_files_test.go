package app

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	domainmail "einfach-mail/internal/domain/mail"
)

type fakeAttachmentBackend struct {
	mu           sync.Mutex
	openPaths    []string
	openErr      error
	savePath     string
	saveErr      error
	openCalls    int
	saveCalls    int
	revealPaths  []string
	openedPaths  []string
	openPathErr  error
	lastDefault  string
}

func (f *fakeAttachmentBackend) OpenDialog(string) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.openCalls++
	return f.openPaths, f.openErr
}

func (f *fakeAttachmentBackend) SaveDialog(_ string, defaultPath string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.saveCalls++
	f.lastDefault = defaultPath
	return f.savePath, f.saveErr
}

func (f *fakeAttachmentBackend) ShowItemInFolder(path string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.revealPaths = append(f.revealPaths, path)
}

func (f *fakeAttachmentBackend) OpenPath(path string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.openedPaths = append(f.openedPaths, path)
	return f.openPathErr
}

func TestDesktopAttachmentFilesLifecycleGating(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	sample := filepath.Join(dir, "sample.txt")
	if err := os.WriteFile(sample, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}

	backend := &fakeAttachmentBackend{
		openPaths: []string{sample},
		savePath:  filepath.Join(dir, "saved.txt"),
	}
	files := newDesktopAttachmentFilesWith(backend)

	// Before markReady: all MyGo dialog/shell operations are refused.
	if _, err := files.PickAttachments(context.Background()); !errors.Is(err, errAttachmentFilesUnavailable) {
		t.Fatalf("PickAttachments before ready = %v, want errAttachmentFilesUnavailable", err)
	}
	if _, _, err := files.ChooseSavePath(context.Background(), "doc.pdf"); !errors.Is(err, errAttachmentFilesUnavailable) {
		t.Fatalf("ChooseSavePath before ready = %v, want errAttachmentFilesUnavailable", err)
	}
	if err := files.OpenSavedFile(sample); !errors.Is(err, errAttachmentFilesUnavailable) {
		t.Fatalf("OpenSavedFile before ready = %v, want errAttachmentFilesUnavailable", err)
	}
	files.ShowInFolder(sample)
	if backend.openCalls != 0 || backend.saveCalls != 0 || len(backend.revealPaths) != 0 || len(backend.openedPaths) != 0 {
		t.Fatalf("backend called before markReady: %+v", backend)
	}

	// Between markReady and close: operations work.
	files.markReady()
	picked, err := files.PickAttachments(context.Background())
	if err != nil || len(picked) != 1 || picked[0].Name != "sample.txt" || picked[0].Size != 5 {
		t.Fatalf("PickAttachments = %+v, %v", picked, err)
	}
	chosen, ok, err := files.ChooseSavePath(context.Background(), "../../evil.pdf")
	if err != nil || !ok || chosen != backend.savePath || backend.lastDefault != "evil.pdf" {
		t.Fatalf("ChooseSavePath = %q, %v, %v (default=%q)", chosen, ok, err, backend.lastDefault)
	}
	files.ShowInFolder(sample)
	if err := files.OpenSavedFile(sample); err != nil {
		t.Fatalf("OpenSavedFile: %v", err)
	}
	if len(backend.revealPaths) != 1 || len(backend.openedPaths) != 1 {
		t.Fatalf("expected 1 reveal and 1 open, got %d / %d", len(backend.revealPaths), len(backend.openedPaths))
	}

	// After close: operations are blocked again.
	files.close()
	if _, err := files.PickAttachments(context.Background()); !errors.Is(err, errAttachmentFilesUnavailable) {
		t.Fatalf("PickAttachments after close = %v, want errAttachmentFilesUnavailable", err)
	}
	if err := files.OpenSavedFile(sample); !errors.Is(err, errAttachmentFilesUnavailable) {
		t.Fatalf("OpenSavedFile after close = %v, want errAttachmentFilesUnavailable", err)
	}
	files.ShowInFolder(sample)
	if len(backend.revealPaths) != 1 {
		t.Fatal("ShowInFolder called backend after close")
	}
}

func TestDesktopAttachmentFilesReadValidation(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	files := newDesktopAttachmentFilesWith(&fakeAttachmentBackend{})

	// Valid regular file
	regular := filepath.Join(dir, "report.pdf")
	if err := os.WriteFile(regular, []byte("%PDF-1.7"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := files.ReadAttachment(context.Background(), regular, 1024)
	if err != nil || out.Name() != "report.pdf" || !bytes.Equal(out.Bytes(), []byte("%PDF-1.7")) {
		t.Fatalf("ReadAttachment regular = %v, %v", out, err)
	}

	// Empty file refused
	empty := filepath.Join(dir, "empty.txt")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := files.ReadAttachment(context.Background(), empty, 1024); !errors.Is(err, domainmail.ErrEmptyAttachment) {
		t.Fatalf("ReadAttachment empty = %v, want ErrEmptyAttachment", err)
	}

	// Oversized file refused before reading into RAM
	big := filepath.Join(dir, "big.bin")
	if err := os.WriteFile(big, bytes.Repeat([]byte("a"), 200), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := files.ReadAttachment(context.Background(), big, 100); !errors.Is(err, domainmail.ErrAttachmentTooLarge) {
		t.Fatalf("ReadAttachment oversize = %v, want ErrAttachmentTooLarge", err)
	}

	// Directory refused
	if _, err := files.ReadAttachment(context.Background(), dir, 1024); !errors.Is(err, errAttachmentNotRegularFile) {
		t.Fatalf("ReadAttachment dir = %v, want errAttachmentNotRegularFile", err)
	}

	// Symlink refused
	link := filepath.Join(dir, "link.pdf")
	if err := os.Symlink(regular, link); err != nil {
		t.Fatal(err)
	}
	if _, err := files.ReadAttachment(context.Background(), link, 1024); !errors.Is(err, errAttachmentNotRegularFile) {
		t.Fatalf("ReadAttachment symlink = %v, want errAttachmentNotRegularFile", err)
	}
}

func TestDesktopAttachmentFilesAtomicWrite0600AndSafety(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	files := newDesktopAttachmentFilesWith(&fakeAttachmentBackend{})

	// Fresh atomic write has 0o600 permissions (non-executable).
	dest := filepath.Join(dir, "invoice.pdf")
	if err := files.WriteAttachmentFile(context.Background(), dest, []byte("%PDF-data")); err != nil {
		t.Fatalf("WriteAttachmentFile: %v", err)
	}
	info, err := os.Lstat(dest)
	if err != nil {
		t.Fatalf("Lstat: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("saved file mode = %o, want 0600", perm)
	}
	got, err := os.ReadFile(dest)
	if err != nil || string(got) != "%PDF-data" {
		t.Fatalf("saved content = %q, %v", got, err)
	}

	// Symlink destination refused, leaving target untouched and no temp files behind.
	target := filepath.Join(dir, "protected.txt")
	if err := os.WriteFile(target, []byte("keep-me"), 0o600); err != nil {
		t.Fatal(err)
	}
	symlinkDest := filepath.Join(dir, "symlink.pdf")
	if err := os.Symlink(target, symlinkDest); err != nil {
		t.Fatal(err)
	}
	if err := files.WriteAttachmentFile(context.Background(), symlinkDest, []byte("overwrite")); !errors.Is(err, errAttachmentUnsafeDest) {
		t.Fatalf("WriteAttachmentFile symlink = %v, want errAttachmentUnsafeDest", err)
	}
	still, _ := os.ReadFile(target)
	if string(still) != "keep-me" {
		t.Fatalf("symlink target modified: %q", still)
	}

	// Directory destination refused.
	subDir := filepath.Join(dir, "adir")
	if err := os.Mkdir(subDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := files.WriteAttachmentFile(context.Background(), subDir, []byte("nope")); !errors.Is(err, errAttachmentUnsafeDest) {
		t.Fatalf("WriteAttachmentFile dir = %v, want errAttachmentUnsafeDest", err)
	}

	// Ensure no leftover temporary files.
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".einfach-mail-att-") {
			t.Errorf("leftover temp file: %s", entry.Name())
		}
	}
}
