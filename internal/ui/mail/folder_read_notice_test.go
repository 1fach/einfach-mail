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
	h.view.startMarkFolderRead(h.inboxRef)
	waitMailUntil(t, tt, func() bool {
		return tt.HasText(folderReadConfirmedNotice) || hasTextContaining(tt, folderReadConfirmedNotice)
	}, "mark folder read confirmation notice")
}

func TestFolderReadNoticeClearsAfterSuccessfulSync(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	tt := ui.NewTester(h.renderShell, 1280, 800)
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
	tt := ui.NewTester(h.renderShell, 1280, 800)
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

func TestFolderReadNoticeStaysWhenEarlierSyncFinishes(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	tt := ui.NewTester(h.renderShell, 1280, 800)
	defer h.view.Close()
	h.waitSynced(t, tt)

	release := make(chan struct{})
	h.provider.MarkFolderFn = func() (appmail.MarkFolderReadReport, error) {
		<-release
		return appmail.FolderLevelReport(appmail.MarkFolderReadConfirmed), nil
	}

	// The sync starts while the request is in flight, so it began before the
	// request was confirmed.
	h.view.startMarkFolderRead(h.inboxRef)
	h.view.loadCacheAndSync()
	close(release)
	waitMailUntil(t, tt, func() bool {
		return hasTextContaining(tt, folderReadConfirmedNotice)
	}, "mark folder read confirmation notice")

	waitMailUntil(t, tt, func() bool {
		return h.view.syncStatus == syncUpToDate && !h.view.syncTaskActive
	}, "earlier sync to finish")
	tt.Frame()
	if !hasTextContaining(tt, folderReadConfirmedNotice) {
		t.Fatalf("notice must stay when a sync that started before the confirmation finishes; texts=%q", tt.Texts())
	}
}
