package mail

import (
	"errors"
	"testing"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/application/applicationtest"
	appmail "einfach-mail/internal/application/mail"
	domainmail "einfach-mail/internal/domain/mail"
)

const folderReadConfirmedNotice = "The server confirmed the request for Inbox."

// confirmFolderRead runs Mark all as read to a confirmed folder-level outcome.
func confirmFolderRead(t *testing.T, h *mailTestHarness, tt *ui.Tester) {
	t.Helper()
	h.provider.MarkFolderFn = func() (appmail.MarkFolderReadReport, error) {
		return appmail.FolderLevelReport(appmail.MarkFolderReadConfirmed), nil
	}
	h.view.commit(func() { h.view.startMarkFolderRead(h.inboxRef) })
	waitMailUntil(t, tt, func() bool {
		return tt.HasText(folderReadConfirmedNotice) || hasTextContaining(tt, folderReadConfirmedNotice)
	}, "mark folder read confirmation notice")
}

func TestFolderReadNoticeClearsAfterSuccessfulSync(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	tt := newTester(t, h.renderShell, 1280, 800)
	defer h.view.Close()
	h.waitSynced(t, tt)
	confirmFolderRead(t, h, tt)

	h.view.Refresh()
	waitMailUntil(t, tt, func() bool {
		return h.view.syncStatus == syncUpToDate && !h.view.syncTaskActive
	}, "sync to finish")
	tt.Frame()
	if hasTextContaining(tt, folderReadConfirmedNotice) {
		t.Fatalf("notice must clear after a successful sync; texts=%q", tt.Texts())
	}
}

func TestFolderReadNoticeStaysAfterFailedSync(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	tt := newTester(t, h.renderShell, 1280, 800)
	defer h.view.Close()
	h.waitSynced(t, tt)
	confirmFolderRead(t, h, tt)

	h.provider.Deltas = map[domainmail.FolderReference][]applicationtest.DeltaStep{
		h.inboxRef: {{Err: errors.New("provider unreachable")}},
	}
	h.view.Refresh()
	waitMailUntil(t, tt, func() bool {
		return h.view.syncStatus == syncFailed && !h.view.syncTaskActive
	}, "sync to fail")
	tt.Frame()
	if !hasTextContaining(tt, folderReadConfirmedNotice) {
		t.Fatalf("notice must stay after a failed sync; texts=%q", tt.Texts())
	}
}

// The account and folder reservations never let a sync and a mark-all-read run
// together, so a sync that began before the confirmation reaches the view only
// as a late completion. The test delivers that completion directly instead of
// racing the two workflows for the reservation.
func TestFolderReadNoticeStaysWhenEarlierSyncFinishes(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	tt := newTester(t, h.renderShell, 1280, 800)
	defer h.view.Close()
	h.waitSynced(t, tt)
	confirmFolderRead(t, h, tt)

	earlierSync := h.view.syncGen
	if h.view.folderRead.syncGen != earlierSync {
		t.Fatalf("confirmation recorded sync generation %d, want %d", h.view.folderRead.syncGen, earlierSync)
	}
	h.view.commit(func() { h.view.finishSync(earlierSync, nil, mailSnapshot{}, nil, nil) })
	tt.Frame()
	if !hasTextContaining(tt, folderReadConfirmedNotice) {
		t.Fatalf("notice must stay when a sync that started before the confirmation finishes; texts=%q", tt.Texts())
	}
}
