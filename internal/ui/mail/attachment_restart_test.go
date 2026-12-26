package mail

import (
	"context"
	"errors"
	"testing"

	"github.com/egoist/mygo/ui"

	appshared "einfach-mail/internal/application/shared"
)

type blockedExport struct {
	*fakeUIAttachmentFiles
	writing chan struct{}
	finish  chan struct{}
}

func (f blockedExport) WriteAttachmentFile(ctx context.Context, path string, bytes []byte) error {
	close(f.writing)
	select {
	case <-f.finish:
		return f.fakeUIAttachmentFiles.WriteAttachmentFile(ctx, path, bytes)
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestAttachmentExportAndRestartExcludeEachOther(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	for _, reader := range []string{"workspace", "pop-out"} {
		t.Run(reader, func(t *testing.T) {
			h, tt, files, attachment, _ := attachmentReaderHarness(t, "report.txt", "text/plain", []byte("synthetic"))
			pane := h.view.mainReader
			if reader == "pop-out" {
				h.view.opts.PopoutHost = &fakePopoutHost{t: t}
				h.view.commit(h.view.popOutReader)
				pane = h.view.popped
			}

			files.setSavePath("/tmp/synthetic-export.txt")
			save := func() { h.view.commit(func() { h.view.startSaveAttachment(pane, attachment) }) }
			settled := func() bool { return !pane.detail.attachSaveActive && h.view.attachSavesInFlight == 0 }
			t.Run("save first", func(t *testing.T) {
				export := blockedExport{files, make(chan struct{}), make(chan struct{})}
				h.view.opts.AttachmentFiles = export
				defer close(export.finish)
				save()
				waitMailUntil(t, tt, func() bool {
					select {
					case <-export.writing:
						return true
					default:
						return false
					}
				}, "disk write entered")
				if r, err := h.reservations.ReserveRestart(); !errors.Is(err, appshared.ErrOperationInProgress) {
					r.Release()
					t.Fatalf("restart during export returned %v", err)
				}
			})
			waitMailUntil(t, tt, settled, "export completed")

			t.Run("restart first", func(t *testing.T) {
				h.view.opts.AttachmentFiles = files
				restart, err := h.reservations.ReserveRestart()
				if err != nil {
					t.Fatal(err)
				}
				defer restart.Release()
				downloads := countCalls(h, "DownloadMessageAttachment")
				save()
				waitMailUntil(t, tt, settled, "new export settled")
				if countCalls(h, "DownloadMessageAttachment") != downloads {
					t.Fatal("a new export downloaded an attachment while restart was reserved")
				}
			})
		})
	}
}
