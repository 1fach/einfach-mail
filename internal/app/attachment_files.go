package app

import (
	"context"
	"errors"
	"io"
	"mime"
	"os"
	"path/filepath"
	"sync"

	"github.com/egoist/mygo"

	domainmail "einfach-mail/internal/domain/mail"
	uimail "einfach-mail/internal/ui/mail"
)

var (
	errAttachmentFilesUnavailable = errors.New("desktop attachment file services unavailable")
	errAttachmentNotRegularFile   = errors.New("attachment path is not a regular file")
	errAttachmentUnsafeDest       = errors.New("attachment save destination is a directory, symlink, or special file")
	errAttachmentOpenBlocked      = errors.New("saved attachment is not eligible for direct open")
)

// attachmentReadFile lets tests prove that the read stays bounded when a file
// grows or misreports its size after Stat.
type attachmentReadFile interface {
	io.ReadCloser
	Stat() (os.FileInfo, error)
}

func openAttachmentReadFile(path string) (attachmentReadFile, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	return f, nil
}

const openPolicySniffBytes = 512

type attachmentFilesBackend interface {
	OpenDialog(title string) ([]string, error)
	SaveDialog(title, defaultPath string) (string, error)
	ShowItemInFolder(path string)
	OpenPath(path string) error
}

// desktopAttachmentFiles refuses MyGo dialog and shell calls before markReady
// and after close, as desktopNotifier does.
type desktopAttachmentFiles struct {
	backend attachmentFilesBackend
	// openRead and rename let tests reach failure paths that a disk cannot produce
	// deterministically.
	openRead func(path string) (attachmentReadFile, error)
	rename   func(oldpath, newpath string) error

	mu     sync.Mutex
	ready  bool
	closed bool
}

var _ uimail.AttachmentFiles = (*desktopAttachmentFiles)(nil)

func newDesktopAttachmentFiles(getWin func() *mygo.Window) *desktopAttachmentFiles {
	return newDesktopAttachmentFilesWith(mygoAttachmentFilesBackend{getWin: getWin})
}

func newDesktopAttachmentFilesWith(backend attachmentFilesBackend) *desktopAttachmentFiles {
	return &desktopAttachmentFiles{
		backend:  backend,
		openRead: openAttachmentReadFile,
		rename:   os.Rename,
	}
}

func (d *desktopAttachmentFiles) markReady() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.ready = true
}

func (d *desktopAttachmentFiles) close() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.closed = true
}

func (d *desktopAttachmentFiles) usable() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.ready && !d.closed && d.backend != nil
}

func (d *desktopAttachmentFiles) PickAttachments(ctx context.Context) ([]uimail.SelectedLocalFile, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !d.usable() {
		return nil, errAttachmentFilesUnavailable
	}
	paths, err := d.backend.OpenDialog("Attach files")
	if err != nil {
		return nil, err
	}
	if len(paths) == 0 {
		return nil, nil
	}
	out := make([]uimail.SelectedLocalFile, 0, len(paths))
	for _, p := range paths {
		if p == "" {
			continue
		}
		file, err := inspectLocalFile(p)
		if err != nil {
			return nil, err
		}
		out = append(out, file)
	}
	return out, nil
}

// InspectAttachment looks at a file again that was picked in an earlier
// session, without reading its content. The path is untrusted: it names what is
// there now, which must be a regular file and not a link.
func (d *desktopAttachmentFiles) InspectAttachment(ctx context.Context, path string) (uimail.SelectedLocalFile, error) {
	if err := ctx.Err(); err != nil {
		return uimail.SelectedLocalFile{}, err
	}
	if !d.usable() {
		return uimail.SelectedLocalFile{}, errAttachmentFilesUnavailable
	}
	return inspectLocalFile(path)
}

func inspectLocalFile(path string) (uimail.SelectedLocalFile, error) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return uimail.SelectedLocalFile{}, errAttachmentNotRegularFile
	}
	name := domainmail.SanitizeAttachmentName(filepath.Base(path))
	return uimail.SelectedLocalFile{
		Path:        path,
		Name:        name,
		ContentType: domainmail.SanitizeAttachmentContentType(mime.TypeByExtension(filepath.Ext(name))),
		Size:        info.Size(),
	}, nil
}

// ReadAttachment does not read oversized files into memory.
func (d *desktopAttachmentFiles) ReadAttachment(
	ctx context.Context,
	path string,
	maxBytes int64,
) (domainmail.OutgoingAttachment, error) {
	if err := ctx.Err(); err != nil {
		return domainmail.OutgoingAttachment{}, err
	}
	if path == "" || maxBytes <= 0 {
		return domainmail.OutgoingAttachment{}, errAttachmentNotRegularFile
	}
	linfo, err := os.Lstat(path)
	if err != nil {
		return domainmail.OutgoingAttachment{}, err
	}
	if !linfo.Mode().IsRegular() {
		return domainmail.OutgoingAttachment{}, errAttachmentNotRegularFile
	}
	if linfo.Size() == 0 {
		return domainmail.OutgoingAttachment{}, domainmail.ErrEmptyAttachment
	}
	if linfo.Size() > maxBytes {
		return domainmail.OutgoingAttachment{}, domainmail.ErrAttachmentTooLarge
	}

	f, err := d.openRead(path)
	if err != nil {
		return domainmail.OutgoingAttachment{}, err
	}
	defer func() { _ = f.Close() }()

	finfo, err := f.Stat()
	if err != nil {
		return domainmail.OutgoingAttachment{}, err
	}
	if !finfo.Mode().IsRegular() {
		return domainmail.OutgoingAttachment{}, errAttachmentNotRegularFile
	}
	if finfo.Size() == 0 {
		return domainmail.OutgoingAttachment{}, domainmail.ErrEmptyAttachment
	}
	if finfo.Size() > maxBytes {
		return domainmail.OutgoingAttachment{}, domainmail.ErrAttachmentTooLarge
	}

	buf, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return domainmail.OutgoingAttachment{}, err
	}
	if len(buf) == 0 {
		return domainmail.OutgoingAttachment{}, domainmail.ErrEmptyAttachment
	}
	if int64(len(buf)) > maxBytes {
		return domainmail.OutgoingAttachment{}, domainmail.ErrAttachmentTooLarge
	}

	baseName := filepath.Base(path)
	ct := mime.TypeByExtension(filepath.Ext(baseName))
	return domainmail.NewOutgoingAttachment(baseName, ct, buf)
}

func (d *desktopAttachmentFiles) ChooseSavePath(ctx context.Context, suggestedName string) (string, bool, error) {
	if err := ctx.Err(); err != nil {
		return "", false, err
	}
	if !d.usable() {
		return "", false, errAttachmentFilesUnavailable
	}
	cleanName := domainmail.SanitizeAttachmentName(suggestedName)
	chosen, err := d.backend.SaveDialog("Save attachment", cleanName)
	if err != nil {
		return "", false, err
	}
	if chosen == "" {
		return "", false, nil
	}
	return chosen, true, nil
}

// WriteAttachmentFile writes atomically with non-executable 0o600 permissions
// and refuses directory or symlink destinations.
func (d *desktopAttachmentFiles) WriteAttachmentFile(ctx context.Context, destPath string, data []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if destPath == "" {
		return errAttachmentUnsafeDest
	}
	if err := checkSafeSaveDestination(destPath); err != nil {
		return err
	}

	dir := filepath.Dir(destPath)
	tmp, err := os.CreateTemp(dir, ".einfach-mail-att-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	committed := false
	defer func() {
		if !committed {
			_ = os.Remove(tmpPath)
		}
	}()

	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpPath, 0o600); err != nil {
		return err
	}
	if err := checkSafeSaveDestination(destPath); err != nil {
		return err
	}
	if err := d.rename(tmpPath, destPath); err != nil {
		return err
	}
	committed = true
	return nil
}

func checkSafeSaveDestination(destPath string) error {
	info, err := os.Lstat(destPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || info.IsDir() || !info.Mode().IsRegular() {
		return errAttachmentUnsafeDest
	}
	return nil
}

func (d *desktopAttachmentFiles) ShowInFolder(path string) {
	if !d.usable() || path == "" {
		return
	}
	d.backend.ShowItemInFolder(path)
}

func (d *desktopAttachmentFiles) OpenSavedFile(path string) error {
	if !d.usable() {
		return errAttachmentFilesUnavailable
	}
	if path == "" {
		return errAttachmentNotRegularFile
	}
	if err := verifySavedFileOpenable(path); err != nil {
		return err
	}
	return d.backend.OpenPath(path)
}

// verifySavedFileOpenable is defense in depth before launching an external
// application. Errors never carry the path.
func verifySavedFileOpenable(path string) error {
	linfo, err := os.Lstat(path)
	if err != nil || !linfo.Mode().IsRegular() {
		return errAttachmentNotRegularFile
	}
	f, err := os.Open(path)
	if err != nil {
		return errAttachmentNotRegularFile
	}
	defer func() { _ = f.Close() }()
	finfo, err := f.Stat()
	if err != nil || !finfo.Mode().IsRegular() || !os.SameFile(linfo, finfo) {
		return errAttachmentNotRegularFile
	}
	head, err := io.ReadAll(io.LimitReader(f, openPolicySniffBytes))
	if err != nil {
		return errAttachmentNotRegularFile
	}
	if domainmail.EvaluateAttachmentOpenPolicy(filepath.Base(path), "", head) != domainmail.OpenPolicyConfirm {
		return errAttachmentOpenBlocked
	}
	return nil
}

type mygoAttachmentFilesBackend struct {
	getWin func() *mygo.Window
}

func (b mygoAttachmentFilesBackend) parent() *mygo.Window {
	if b.getWin == nil {
		return nil
	}
	return b.getWin()
}

func (b mygoAttachmentFilesBackend) OpenDialog(title string) ([]string, error) {
	return mygo.Dialog.Open(mygo.OpenDialogOptions{
		Parent:   b.parent(),
		Title:    title,
		Multiple: true,
	})
}

func (b mygoAttachmentFilesBackend) SaveDialog(title, defaultPath string) (string, error) {
	return mygo.Dialog.Save(mygo.SaveDialogOptions{
		Parent:      b.parent(),
		Title:       title,
		DefaultPath: defaultPath,
	})
}

func (mygoAttachmentFilesBackend) ShowItemInFolder(path string) {
	mygo.Shell.ShowItemInFolder(path)
}

func (mygoAttachmentFilesBackend) OpenPath(path string) error {
	return mygo.Shell.OpenPath(path)
}
