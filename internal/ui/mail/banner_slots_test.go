package mail

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

// requireOneSyncFailureAlert wants the failure shown once, in the pane that
// replaced the reader.
func requireOneSyncFailureAlert(t *testing.T, tt *ui.Tester, where string) {
	t.Helper()
	tt.Frame()
	if got := alertNames(tt); len(got) != 1 || !hasTextContaining(tt, syncFailureWant) {
		t.Errorf("%s shows %d alerts %q, want the one sync failure banner", where, len(got), got)
	}
}

func TestBannersShowAboveTheInlineComposer(t *testing.T) {
	h := newPopoutHarness(t)
	openInline(t, h)
	failSync(t, h.mailTestHarness, h.tt)
	requireOneSyncFailureAlert(t, h.tt, "the inline composer slot")
}

func TestBannersShowInThePoppedOutReaderPlaceholder(t *testing.T) {
	h := newPopoutHarness(t)
	h.read(t, firstRow, "r1")
	click(t, h.tt, popOutLabel)
	if !h.tt.HasText(readerPoppedPlaceholder) {
		t.Fatalf("no popped-out placeholder; texts %q", h.tt.Texts())
	}
	failSync(t, h.mailTestHarness, h.tt)
	requireOneSyncFailureAlert(t, h.tt, "the popped-out reader placeholder")
}

// The compact reader has the back strip of its own, and the opened message
// does not add a second command strip under it.
func TestCompactReaderDrawsOneCommandStrip(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	none := domainshared.None[domainmail.FollowUpFlagStatus]()
	msg := makeTestMessage(h.inboxRef, "k1", "Alice", "alice@example.test", "Compact note", "Preview", h.now.Add(-time.Hour), domainmail.ReadStateRead, none)
	h.cache.SeedMessage(msg, domainshared.Some(domainmail.NewMessageBody(domainmail.BodyTypeText, "Body")))
	tt := newTester(t, h.renderShell, 640, 800)
	t.Cleanup(h.view.Close)
	h.waitSynced(t, tt)

	click(t, tt, "Alice <alice@example.test>. Compact note")
	waitMailUntil(t, tt, func() bool { return h.view.mainReader.detail.kind == detailOpened && tt.HasText("Body") }, "the compact reader")
	tt.Frame()
	strips := 0
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleToolbar && info.Name == "Reply actions" && !info.Offscreen {
			strips++
		}
	}
	if strips != 1 {
		t.Errorf("the compact reader draws %d command strips, want 1", strips)
	}
}
