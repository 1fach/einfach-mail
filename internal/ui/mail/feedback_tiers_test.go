package mail

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	appmail "einfach-mail/internal/application/mail"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/ui/components"
)

// statusToastShown relies on the status toast being the only feedback with a
// Dismiss button. The inline banners of an uncertain write have none.
func statusToastShown(tt *ui.Tester) bool {
	_, ok := tt.AccessByRole(ui.RoleButton, "Dismiss")
	return ok
}

func TestAMoveFinishesAsAToastThatOffersShowInFolderAndGoesByItself(t *testing.T) {
	h, tt := openedHarness(t, allMailCapabilities())
	clickCommandBarAction(t, tt, "Archive")
	waitMailUntil(t, tt, func() bool { return tt.HasText("Moved to Archive.") }, "the move toast")

	if !statusToastShown(tt) {
		t.Fatalf("the move result is not a status toast; texts=%q", tt.Texts())
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, showInFolderLabel); !ok {
		t.Errorf("the move toast has no %q action; texts=%q", showInFolderLabel, tt.Texts())
	}
	if h.view.mainReader.detail.kind != detailEmpty {
		t.Errorf("the reader still holds the moved message (detail %v), not an empty pane", h.view.mainReader.detail.kind)
	}
	tt.Advance(10 * time.Second)
	if tt.HasText("Moved to Archive.") || statusToastShown(tt) {
		t.Errorf("the move toast did not go by itself; texts=%q", tt.Texts())
	}
	if h.view.toastShowing {
		t.Error("the view still believes a toast is up after it closed")
	}
}

func TestAConfirmedReadStateIsAToastNotABanner(t *testing.T) {
	_, tt := openedHarness(t, allMailCapabilities())
	clickCommandBarAction(t, tt, "Mark as read")
	waitMailUntil(t, tt, func() bool { return tt.HasText("Marked read") }, "the read-state result")
	if !statusToastShown(tt) {
		t.Errorf("a confirmed read-state change is not a toast; texts=%q", tt.Texts())
	}
}

func TestAnUncertainWriteStaysInAPersistentBannerNeverAToast(t *testing.T) {
	h, tt := openedHarness(t, allMailCapabilities())
	h.provider.SetReadStateFn = func(domainmail.ReadState) (domainmail.ReadState, error) {
		return 0, appmail.ErrMessageUpdateOutcomeUnknown
	}
	clickCommandBarAction(t, tt, "Mark as read")
	const banner = "A message change in this folder needs syncing."
	waitMailUntil(t, tt, func() bool { return tt.HasText(banner) }, "the uncertain-write banner")
	tt.Advance(60 * time.Second)
	if !tt.HasText(banner) {
		t.Fatalf("the uncertain-write banner went by itself; texts=%q", tt.Texts())
	}
	if statusToastShown(tt) {
		t.Errorf("an uncertain write was announced as a status toast; texts=%q", tt.Texts())
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, "Dismiss"); ok {
		t.Error("the persistent banner can be dismissed")
	}
}

func TestADefiniteFailureIsAnErrorToast(t *testing.T) {
	h, tt := openedHarness(t, allMailCapabilities())
	h.provider.SetReadStateFn = func(domainmail.ReadState) (domainmail.ReadState, error) {
		return 0, errors.New("rejected before it was sent")
	}
	clickCommandBarAction(t, tt, "Mark as read")
	waitMailUntil(t, tt, statusToastShownFn(tt), "the failure toast")
	tt.Advance(30 * time.Second)
	if !statusToastShown(tt) {
		t.Errorf("an error toast went by itself; it stays until it is closed; texts=%q", tt.Texts())
	}
}

func statusToastShownFn(tt *ui.Tester) func() bool {
	return func() bool { return statusToastShown(tt) }
}

func TestASavedAttachmentIsAToastWithShowInFolder(t *testing.T) {
	h, tt, files, att, _ := attachmentReaderHarness(t, "report.txt", "text/plain", []byte("harmless notes"))
	files.setSavePath("/tmp/report.txt")
	saveAttachmentAndWait(t, h, tt, att)
	waitMailUntil(t, tt, func() bool { return tt.HasText("Attachment saved.") }, "the saved toast")
	if !statusToastShown(tt) {
		t.Fatalf("the saved result is not a status toast; texts=%q", tt.Texts())
	}
	tt.Advance(10 * time.Second)
	if tt.HasText("Attachment saved.") {
		t.Error("the saved toast stayed")
	}
}

func TestAnAttachmentErrorIsAnErrorToast(t *testing.T) {
	h, tt, files, att, _ := attachmentReaderHarness(t, "report.txt", "text/plain", []byte("harmless notes"))
	files.setSavePath("/tmp/report.txt")
	h.provider.AttachmentBytesByID = map[string][]byte{}
	delete(h.view.mainReader.detail.savedAttachments, att.ID().Value())
	h.view.commit(func() { h.view.startSaveAttachment(h.view.mainReader, att) })
	waitMailUntil(t, tt, statusToastShownFn(tt), "an error toast after the download failed")
}

func TestAttachmentRowMenuOffersSaveThenOpenAndShowOnlyWhenTheySafelyApply(t *testing.T) {
	h, tt, files, att, _ := attachmentReaderHarness(t, "report.txt", "text/plain", []byte("harmless notes"))
	rightClickRow := func() []string {
		t.Helper()
		rect, ok := attachmentRect(tt, "report.txt")
		if !ok {
			t.Fatalf("the attachment row is not shown; texts=%q", tt.Texts())
		}
		tt.RightClickAt(ui.Point{X: rect.X + rect.W/2, Y: rect.Y + rect.H/2})
		menu := shownMenu(tt)
		closeMenu(tt)
		return menu
	}

	if got := rightClickRow(); strings.Join(got, "|") != "Preview|-|Save as…" {
		t.Fatalf("menu of an unsaved attachment = %q, want only Preview and Save as…", got)
	}

	files.setSavePath("/tmp/report.txt")
	saveAttachmentAndWait(t, h, tt, att)
	if got := rightClickRow(); strings.Join(got, "|") != "Preview|-|Save as…|Open…|Show in folder" {
		t.Fatalf("menu of a saved attachment = %q", got)
	}

	files.setSavePath("/tmp/report.sh")
	saveAttachmentAndWait(t, h, tt, att)
	if got := rightClickRow(); strings.Join(got, "|") != "Preview|-|Save as…|Show in folder" {
		t.Fatalf("menu of a saved attachment with a blocked name = %q, want no Open…", got)
	}

	rect, _ := attachmentRect(tt, "report.txt")
	tt.RightClickAt(ui.Point{X: rect.X + rect.W/2, Y: rect.Y + rect.H/2})
	if err := chooseMenuItem(tt, "Show in folder"); err != nil {
		t.Fatalf("choose Show in folder: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return files.revealedCount() == 1 }, "the folder to be shown")
	if files.openedCount() != 0 {
		t.Error("showing in the folder opened the file")
	}
}

func TestAttachmentRowMenuOpenAsksForConfirmationBeforeAnythingOpens(t *testing.T) {
	h, tt, files, att, _ := attachmentReaderHarness(t, "report.txt", "text/plain", []byte("harmless notes"))
	files.setSavePath("/tmp/report.txt")
	saveAttachmentAndWait(t, h, tt, att)
	rect, _ := attachmentRect(tt, "report.txt")
	tt.RightClickAt(ui.Point{X: rect.X + rect.W/2, Y: rect.Y + rect.H/2})
	if err := chooseMenuItem(tt, "Open…"); err != nil {
		t.Fatalf("choose Open…: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Open saved attachment?") {
		t.Fatalf("Open… did not ask first; texts=%q", tt.Texts())
	}
	if files.openedCount() != 0 {
		t.Error("the file opened before the confirmation")
	}
}

func htmlLinksHarness(t *testing.T, n int) (*mailTestHarness, *ui.Tester) {
	t.Helper()
	h := newMailTestHarness(t, allMailCapabilities())
	var body strings.Builder
	body.WriteString("<p>Read ")
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&body, `<a href="https://site%03d.example.test/docs/page%03d">link %03d</a> `, i, i, i)
	}
	body.WriteString("</p>")
	msg := makeTestMessage(h.inboxRef, "html", "Alice", "alice@example.test", "Links", "Preview", h.now.Add(-time.Hour), domainmail.ReadStateRead, domainshared.None[domainmail.FollowUpFlagStatus]())
	h.cache.SeedMessage(msg, domainshared.Some(domainmail.NewMessageBody(domainmail.BodyTypeHTML, body.String())))
	tt := newTester(t, h.renderShell, 1600, 900)
	t.Cleanup(h.view.Close)
	h.waitSynced(t, tt)
	if err := tt.Click("Alice <alice@example.test>. Links"); err != nil {
		t.Fatalf("open: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return tt.HasText("link 001") }, "the body to render")
	return h, tt
}

func TestLinksMenuShowsHostAboveThePathAndCapsAtOneHundred(t *testing.T) {
	_, tt := htmlLinksHarness(t, 130)
	if err := tt.Click("Message links"); err != nil {
		t.Fatalf("open the Links menu: %v", err)
	}
	menu := shownMenu(tt)
	closeMenu(tt)
	if len(menu) < 3 {
		t.Fatalf("Links menu = %q", menu)
	}
	if menu[0] != "site001.example.test" {
		t.Errorf("first row = %q, want the host alone, as the label", menu[0])
	}
	omitted := menu[len(menu)-1]
	if omitted != "Additional links omitted." || menu[len(menu)-2] != "-" {
		t.Errorf("menu ends %q, want a separator and the omitted note", menu[len(menu)-2:])
	}
	links := 0
	for _, item := range menu[:len(menu)-2] {
		if strings.HasSuffix(item, ".example.test") {
			links++
		}
	}
	if links > 100 {
		t.Errorf("the Links menu lists %d destinations, want at most 100", links)
	}
	if err := tt.Click("Message links"); err != nil {
		t.Fatalf("reopen: %v", err)
	}
	if err := chooseMenuItem(tt, omitted); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Errorf("the omitted note is choosable: %v", err)
	}
}

func TestChoosingALinkOpensItOnlyThroughTheLinkPolicy(t *testing.T) {
	_, tt := htmlLinksHarness(t, 2)
	if err := tt.Click("Message links"); err != nil {
		t.Fatalf("open the Links menu: %v", err)
	}
	if err := chooseMenuItem(tt, "site002.example.test"); err != nil {
		t.Fatalf("choose: %v", err)
	}
	opened := tt.OpenedURLs()
	if len(opened) != 1 || opened[0] != "https://site002.example.test/docs/page002" {
		t.Errorf("opened %q", opened)
	}
}

func linkPillShown(tt *ui.Tester, host string) bool {
	_, ok := tt.AccessByRole(ui.RoleGroup, "Link destination https://"+host+"/docs/page001")
	return ok
}

func hoverText(t *testing.T, tt *ui.Tester, text string) {
	t.Helper()
	rect, ok := tt.Find(text)
	if !ok {
		t.Fatalf("%q is not shown; texts=%q", text, tt.Texts())
	}
	tt.MoveTo(ui.Point{X: rect.X + rect.W/2, Y: rect.Y + rect.H/2})
	tt.Frame()
}

func TestHoveringABodyLinkShowsItsDestinationInThePillAndLeavingHidesIt(t *testing.T) {
	_, tt := htmlLinksHarness(t, 3)
	if linkPillShown(tt, "site001.example.test") {
		t.Fatal("the pill shows with nothing hovered")
	}
	hoverText(t, tt, "link 001")
	if !linkPillShown(tt, "site001.example.test") {
		t.Fatalf("hovering the link shows no pill; texts=%q", tt.Texts())
	}
	tt.MoveTo(ui.Point{X: 1, Y: 1})
	tt.Frame()
	if linkPillShown(tt, "site001.example.test") {
		t.Error("the pill stays after the pointer left the link")
	}
}

func TestTheLinkPillStaysHiddenWhileAToastIsUp(t *testing.T) {
	h, tt := htmlLinksHarness(t, 3)
	hoverText(t, tt, "link 001")
	if !linkPillShown(tt, "site001.example.test") {
		t.Fatal("the pill is not shown before the toast")
	}
	h.view.commit(func() { h.view.notify(components.StatusToastSpec{Kind: components.StatusSuccess, Message: "Copied."}) })
	tt.Frame()
	if !tt.HasText("Copied.") {
		t.Fatalf("the toast is not up; texts=%q", tt.Texts())
	}
	if linkPillShown(tt, "site001.example.test") {
		t.Error("the link pill shows over the status toast")
	}
	tt.Advance(10 * time.Second)
	hoverText(t, tt, "link 001")
	if !linkPillShown(tt, "site001.example.test") {
		t.Errorf("the pill did not come back once the toast closed; texts=%q", tt.Texts())
	}
}

func TestTheLinkPillStaysHiddenWhileTheLinksMenuIsOpen(t *testing.T) {
	h, tt := htmlLinksHarness(t, 3)
	hoverText(t, tt, "link 001")
	if !linkPillShown(tt, "site001.example.test") {
		t.Fatal("the pill is not shown before the menu")
	}
	if err := tt.Click("Message links"); err != nil {
		t.Fatalf("open the Links menu: %v", err)
	}
	if !h.view.mainReader.linksOpen.Peek() {
		t.Error("opening the Links menu did not record it as open")
	}
	if linkPillShown(tt, "site001.example.test") {
		t.Error("the link pill shows beside the open Links menu")
	}
	closeMenu(tt)
	tt.Frame()
	if h.view.mainReader.linksOpen.Peek() {
		t.Error("the Links menu is recorded open after it closed")
	}
	h.view.mainReader.linksOpen.Set(true)
	h.view.commit(func() { h.view.mainReader.previewedLinks = []string{"https://site001.example.test/docs/page001"} })
	if !h.view.linkPillSuppressed(h.view.mainReader) {
		t.Error("an open Links menu does not suppress the pill")
	}
	h.view.mainReader.linksOpen.Set(false)
	h.view.commit(func() { h.view.toastShowing = true })
	if !h.view.linkPillSuppressed(h.view.mainReader) {
		t.Error("a showing toast does not suppress the pill")
	}
	h.view.commit(func() { h.view.toastShowing = false })
	if h.view.linkPillSuppressed(h.view.mainReader) {
		t.Error("the pill is suppressed with no menu and no toast")
	}
}
