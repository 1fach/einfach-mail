package mail

import (
	"errors"
	"image"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/application/applicationtest"
	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/ui/icons"
	"einfach-mail/internal/ui/theme"
)

const readingHTML = `<p>Hello <b>team</b>, read <a href="https://mail.example.test/thread?id=1">this thread</a>.</p>` +
	`<p>Also <a href="mailto:ada@example.test">write to Ada</a>.</p>` +
	`<ul><li>First item</li><li>Second item</li></ul>`

// readingHarness opens an HTML message with one attachment, one category and
// two links, in a window wide enough to split the panes.
func readingHarness(t *testing.T) (*mailTestHarness, *ui.Tester) {
	t.Helper()
	h := newMailTestHarness(t, allMailCapabilities())
	files := newFakeUIAttachmentFiles()
	files.saveChosen = true
	h.view.opts.AttachmentFiles = files

	msg := makeMessageWithHasAttachments(h.inboxRef, "msg-read", "Quarterly plan", domainshared.Some(true), h.now.Add(-time.Hour))
	msg = categorized(t, msg, "Planning")
	h.cache.SeedMessage(msg, domainshared.Some(domainmail.NewMessageBody(domainmail.BodyTypeHTML, readingHTML)))
	id := applicationtest.Must(domainmail.NewAttachmentID("att-1"))
	att := applicationtest.Must(domainmail.NewAttachment(id, "report.pdf", "application/pdf", domainshared.Some(int64(2048)), domainmail.AttachmentKindFile, false))
	h.provider.AttachmentsByMessage = map[domainshared.MessageID][]domainmail.Attachment{msg.ID(): {att}}
	h.provider.AttachmentBytesByID = map[string][]byte{"att-1": []byte("%PDF")}

	h.view.commit(func() { h.view.folders = h.provider.Folders })
	h.view.commit(func() { h.view.setSelectedFolder(&h.inboxRef) })
	h.view.commit(func() { h.view.messages = []domainmail.Message{msg} })
	h.view.commit(func() { h.view.syncStatus = syncUpToDate })

	tt := newTester(t, h.renderShell, 1600, 900)
	t.Cleanup(h.view.Close)
	tt.Frame()
	h.view.commit(func() { h.view.openMessage(msg.ID()) })
	waitMailUntil(t, tt, func() bool {
		return h.view.mainReader.detail.kind == detailOpened && h.view.mainReader.detail.attachState == attachLoaded && tt.HasText("Hello")
	}, "the message and its attachment")
	tt.Frame()
	return h, tt
}

// readerAvatar is the sender's avatar in the reading pane, as the list rows
// draw one with the same name.
func readerAvatar(t *testing.T, tt *ui.Tester, name string) ui.AccessInfo {
	t.Helper()
	pane := readerPaneBounds(t, tt)
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleImage && info.Name == name && info.Bounds.X >= pane.X {
			return info
		}
	}
	t.Fatalf("no avatar %q in the reading pane", name)
	return ui.AccessInfo{}
}

func readerPaneBounds(t *testing.T, tt *ui.Tester) ui.Rect {
	t.Helper()
	pane, ok := tt.AccessByRole(ui.RoleGroup, "Message reader")
	if !ok {
		t.Fatalf("no reading pane; texts %q", tt.Texts())
	}
	return pane.Bounds
}

func TestReaderStripPutsReplyAndTriageLeftAndTheRestRight(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	_, tt := readingHarness(t)

	pane := readerPaneBounds(t, tt)
	strip := func(name string) ui.Rect {
		info, ok := tt.AccessByRole(ui.RoleToolbar, name)
		if !ok {
			t.Fatalf("no %q capsule", name)
		}
		return info.Bounds
	}
	reply, triage, dispose, more := strip("Reply actions"), strip("Triage actions"), strip("Dispose actions"), strip("More actions")
	if reply.X > pane.X+16+1 {
		t.Errorf("reply capsule starts at %v, want the strip's left padding of 16", reply.X-pane.X)
	}
	if triage.X < reply.X+reply.W {
		t.Errorf("triage capsule at %v overlaps reply %v", triage, reply)
	}
	if right := pane.X + pane.W - (more.X + more.W); right > 17 || right < 15 {
		t.Errorf("more capsule ends %v from the pane's right edge, want 16", right)
	}
	if gap := dispose.X - (triage.X + triage.W); gap < 80 {
		t.Errorf("dispose capsule sits %v after triage, want the strip's two sides apart", gap)
	}
	if mid := reply.Y + reply.H/2 - pane.Y; mid < 24 || mid > 28 {
		t.Errorf("reply capsule centred at %v, want the middle of the 52 px strip", mid)
	}
}

func TestOpenedMessageHeaderNamesTheSenderAndDropsTheLabels(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	_, tt := readingHarness(t)

	pane := readerPaneBounds(t, tt)
	subject, ok := tt.AccessByRole(ui.RoleHeading, "Quarterly plan")
	if !ok {
		t.Fatalf("no subject heading; texts %q", tt.Texts())
	}
	if subject.Bounds.H < 24 {
		t.Errorf("subject is %v px tall, want the 24 px title", subject.Bounds.H)
	}
	if want := pane.X + 40; subject.Bounds.X < want-1 || subject.Bounds.X > want+1 {
		t.Errorf("subject starts at %v, want the card's side padding %v", subject.Bounds.X, want)
	}
	avatar := readerAvatar(t, tt, "Bob")
	if avatar.Bounds.W != theme.AvatarLarge || avatar.Bounds.H != theme.AvatarLarge {
		t.Errorf("sender avatar = %+v, want a %v px image", avatar, theme.AvatarLarge)
	}
	if !tt.HasText("bob@example.test") {
		t.Errorf("the sender's address is missing; texts %q", tt.Texts())
	}
	for _, gone := range []string{"From: ", "Received: ", "Folder: ", "Unread", "Flagged", "Flag complete", "High importance"} {
		if hasTextContaining(tt, gone) {
			t.Errorf("the header still says %q", gone)
		}
	}
	for _, text := range tt.Texts() {
		if strings.HasPrefix(text, "To ") {
			t.Errorf("the header still has the line %q", text)
		}
	}
	// The time is the last thing on the sender's row, at the card's edge.
	var when ui.Rect
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleText && info.Bounds.Y >= avatar.Bounds.Y && info.Bounds.Y < avatar.Bounds.Y+avatar.Bounds.H &&
			info.Bounds.X > avatar.Bounds.X+avatar.Bounds.W && info.Bounds.X+info.Bounds.W > when.X+when.W {
			when = info.Bounds
		}
	}
	if when.W == 0 {
		t.Fatalf("no time of day in %q", tt.Texts())
	}
	if right, want := when.X+when.W, pane.X+pane.W-40; right < want-1 || right > want+1 {
		t.Errorf("the time ends at %v, want the card's right edge %v", right, want)
	}
}

func TestReadingCardStacksNoticeAboveAttachmentsAboveBody(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	_, tt := readingHarness(t)

	sender := readerAvatar(t, tt, "Bob").Bounds
	notice, ok := tt.Find(textOnlyBlockedNotice)
	if !ok {
		t.Fatalf("no HTML notice; texts %q", tt.Texts())
	}
	chip, ok := attachmentRect(tt, "report.pdf")
	if !ok {
		t.Fatal("no attachment chip")
	}
	body, ok := tt.Find("First item")
	if !ok {
		t.Fatal("no body text")
	}
	if !(sender.Y < notice.Y && notice.Y < chip.Y && chip.Y < body.Y) {
		t.Errorf("order sender %v, notice %v, attachment %v, body %v, want it top down", sender.Y, notice.Y, chip.Y, body.Y)
	}
	if hasTextContaining(tt, "Attachments (") {
		t.Error("the attachments still have a heading")
	}
	for _, button := range []string{"Save…", "Show in folder", "Open…"} {
		if _, ok := tt.AccessByRole(ui.RoleButton, button); ok {
			t.Errorf("the attachment row still has a %q button", button)
		}
	}
	if tt.HasText("•") {
		t.Error("a list item still draws a bullet glyph")
	}

	chipInfo := mustAccessNamed(t, tt, "Preview report.pdf")
	if chipInfo.Bounds.H < 46 || chipInfo.Bounds.H > 52 {
		t.Errorf("the chip is %v px tall, want its 32 px tile and 8 px padding", chipInfo.Bounds.H)
	}
	if chipInfo.Bounds.W > 320 {
		t.Errorf("the chip is %v px wide, want one that hugs its name", chipInfo.Bounds.W)
	}
	meta := "PDF · 2.0 KB"
	if !hasTextContaining(tt, meta) {
		t.Errorf("no %q in %q", meta, tt.Texts())
	}
}

func TestHTMLNoticeIsABannerWithAShieldAndQuietButtons(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	_, tt := readingHarness(t)

	toggle, ok := tt.AccessByRole(ui.RoleButton, "Load HTML")
	if !ok || toggle.Bounds.H != 28 {
		t.Fatalf("Load HTML = %+v (found %v), want a 28 px button", toggle.Bounds, ok)
	}
	links := mustAccessNamed(t, tt, "Message links")
	if links.Bounds.H != 28 {
		t.Fatalf("Message links = %+v, want a 28 px button", links.Bounds)
	}
	notice, _ := tt.Find(textOnlyBlockedNotice)
	// The banner's padding is 8 around a 28 px button, in a 1 px border.
	if gap := toggle.Bounds.Y - notice.Y; gap < -20 || gap > 20 {
		t.Errorf("the notice text and its buttons are %v px apart", gap)
	}
	p := theme.Light()
	if !hasColorIn(tt, ui.Rect{X: notice.X - 40, Y: notice.Y - 12, W: 40, H: notice.H + 24}, p.Info.Base, 24) {
		t.Error("no info-colored shield before the notice")
	}
}

func TestReaderBodyLinksAreUnderlinedInTheAccentColor(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	_, tt := readingHarness(t)

	link, ok := tt.AccessByRole(ui.RoleLink, "this thread")
	if !ok {
		t.Fatalf("no link; texts %q", tt.Texts())
	}
	img := tt.Image()
	accent := theme.Light().TextAccent
	want := image.Rect(int(link.Bounds.X), int(link.Bounds.Y), int(link.Bounds.X+link.Bounds.W), int(link.Bounds.Y+link.Bounds.H)+4)
	// An underline is a line of accent pixels as wide as the text under it.
	best := 0
	for y := want.Min.Y; y < want.Max.Y; y++ {
		run := 0
		for x := want.Min.X; x < want.Max.X; x++ {
			r, g, b, _ := img.At(x, y).RGBA()
			if near(int(r>>8), int(accent.R), 40) && near(int(g>>8), int(accent.G), 40) && near(int(b>>8), int(accent.B), 40) {
				run++
			}
		}
		best = max(best, run)
	}
	if float32(best) < link.Bounds.W*0.7 {
		t.Errorf("the longest accent run in the link is %d px of %v, want an underline", best, link.Bounds.W)
	}
}

func near(a, b, tol int) bool { return a-b <= tol && b-a <= tol }

func TestMessageCategoriesSitBesideTheSubjectInTallChips(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	_, tt := readingHarness(t)

	subject, _ := tt.AccessByRole(ui.RoleHeading, "Quarterly plan")
	chips := mustAccessNamed(t, tt, "Categories: Planning")
	if chips.Bounds.H != 22 {
		t.Errorf("the category chips are %v px tall, want 22", chips.Bounds.H)
	}
	if chips.Bounds.X < subject.Bounds.X+subject.Bounds.W {
		t.Errorf("the chips at %v are not beside the subject that ends at %v", chips.Bounds.X, subject.Bounds.X+subject.Bounds.W)
	}
}

// requireMenuIcons wants every item of the open menu to lead with an icon,
// which the access tree does not show. The icon is the ink in the first 8 to 24
// px of the row, and the label starts after a gap of 10 px. A row without an
// icon has its label there, and ink in the gap.
func requireMenuIcons(t *testing.T, tt *ui.Tester, what string) {
	t.Helper()
	tt.Frame()
	img := tt.Image()
	items := 0
	for _, item := range menuEntries(tt) {
		if item.Role != ui.RoleMenuItem {
			continue
		}
		items++
		x0, y0 := int(item.Bounds.X), int(item.Bounds.Y)
		rows := int(item.Bounds.H)
		bg := img.RGBAAt(x0+3, y0+rows/2)
		ink := func(from, to, threshold int) bool {
			for x := x0 + from; x < x0+to; x++ {
				for y := y0; y < y0+rows; y++ {
					got := img.RGBAAt(x, y)
					if absByte(got.R, bg.R)+absByte(got.G, bg.G)+absByte(got.B, bg.B) > threshold {
						return true
					}
				}
			}
			return false
		}
		if !ink(8, 24, 24) || ink(26, 32, 60) {
			t.Errorf("%s: %q does not start with an icon and a gap before its label", what, item.Name)
		}
	}
	if items == 0 {
		t.Errorf("%s: no menu is open; texts %q", what, tt.Texts())
	}
}

func absByte(a, b uint8) int {
	if a > b {
		return int(a - b)
	}
	return int(b - a)
}

func TestEveryMenuOfTheReadingPaneDrawsItsIcons(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	_, tt := readingHarness(t)

	closeMenu := func() {
		tt.Key(0, ui.KeyEscape)
		tt.Frame()
	}

	if err := tt.RightClick("Preview report.pdf"); err != nil {
		t.Fatal(err)
	}
	requireMenuIcons(t, tt, "attachment menu")
	closeMenu()

	if err := tt.RightClick("Alice <alice@example.test>. Quarterly plan"); err != nil {
		// The row names more than the sender and subject when it has extras.
		row, ok := firstAccessContaining(tt, "Quarterly plan")
		if !ok {
			t.Fatal(err)
		}
		tt.RightClickAt(ui.Point{X: row.Bounds.X + row.Bounds.W/2, Y: row.Bounds.Y + row.Bounds.H/2})
	}
	requireMenuIcons(t, tt, "message row menu")
	closeMenu()

	more, ok := capsuleButton(tt, moreLabel)
	if !ok {
		t.Fatal("no More button")
	}
	tt.ClickAt(ui.Point{X: more.Bounds.X + more.Bounds.W/2, Y: more.Bounds.Y + more.Bounds.H/2})
	requireMenuIcons(t, tt, "More menu")
	closeMenu()

	if err := tt.RightClick("Projects"); err != nil {
		t.Fatal(err)
	}
	requireMenuIcons(t, tt, "folder menu")
	closeMenu()

}

func firstAccessContaining(tt *ui.Tester, part string) (ui.AccessInfo, bool) {
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleListItem && strings.Contains(info.Name, part) {
			return info, true
		}
	}
	return ui.AccessInfo{}, false
}

func TestMessageLinksMenuLeadsWithAStrongHostAndAnIcon(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	_, tt := readingHarness(t)

	// The HTML has to be loaded for its links to list.
	if err := tt.Click("Message links"); err != nil {
		t.Fatal(err)
	}
	items := menuEntries(tt)
	if len(items) != 2 {
		t.Fatalf("links menu has %d rows, want 2: %q", len(items), shownMenu(tt))
	}
	requireMenuIcons(t, tt, "links menu")
	for _, item := range items {
		if item.Bounds.H < 44 {
			t.Errorf("%q is %v px tall, want the 44 px rows of the links menu", item.Name, item.Bounds.H)
		}
	}
	menu, _ := tt.AccessByRole(ui.RoleMenu, "")
	if menu.Bounds.W != 0 && menu.Bounds.W < 360 {
		t.Errorf("the links menu is %v px wide, want at least 360", menu.Bounds.W)
	}
}

func TestFeedbackBannersSitInTheReadingPaneBelowTheStrip(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	h, tt := readingHarness(t)

	const message = "Synthetic draft notice."
	h.view.commit(func() { h.view.draftNotice = draftNotice{msg: message, tone: theme.ToneInfo} })
	tt.Frame()
	notice, ok := tt.Find(message)
	if !ok {
		t.Fatalf("no banner; texts %q", tt.Texts())
	}
	pane := readerPaneBounds(t, tt)
	strip, _ := tt.AccessByRole(ui.RoleToolbar, "Reply actions")
	if notice.X < pane.X {
		t.Errorf("the banner at x=%v is left of the reading pane at %v", notice.X, pane.X)
	}
	if notice.Y < strip.Bounds.Y+strip.Bounds.H {
		t.Errorf("the banner at y=%v is not under the command strip that ends at %v", notice.Y, strip.Bounds.Y+strip.Bounds.H)
	}
	subject, _ := tt.AccessByRole(ui.RoleHeading, "Quarterly plan")
	if notice.Y > subject.Bounds.Y {
		t.Errorf("the banner at y=%v is not above the subject at %v", notice.Y, subject.Bounds.Y)
	}
}

func TestFeedbackBannersLeadTheListWhenItFillsTheWindow(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	h := newMailTestHarness(t, allMailCapabilities())
	tt := newTester(t, h.renderShell, 520, 800)
	t.Cleanup(h.view.Close)
	h.waitSynced(t, tt)

	const message = "Synthetic draft notice."
	h.view.commit(func() { h.view.draftNotice = draftNotice{msg: message, tone: theme.ToneInfo} })
	tt.Frame()
	notice, ok := tt.Find(message)
	if !ok {
		t.Fatalf("no banner; texts %q", tt.Texts())
	}
	search, _ := tt.AccessByRole(ui.RoleTextField, "Search messages")
	if search.Bounds.W == 0 {
		t.Fatalf("no search field; texts %q", tt.Texts())
	}
	if notice.Y > search.Bounds.Y {
		t.Errorf("the banner at y=%v is not above the search field at %v", notice.Y, search.Bounds.Y)
	}
}

func TestSignInAndPermissionNoticesWearTheShield(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	h := newMailTestHarness(t, allMailCapabilities())
	h.view.commit(func() {
		h.view.syncStatus = syncFailed
		h.view.syncErr = appshared.ErrSignInRequired
	})
	if spec, ok := h.view.syncFailureNotice(h.now); !ok || spec.Icon != icons.ShieldWarning {
		t.Errorf("sync failure for a sign in = %+v (shown %v), want the shield", spec.Icon, ok)
	}
	h.view.commit(func() { h.view.syncErr = errors.New("synthetic network failure") })
	if spec, _ := h.view.syncFailureNotice(h.now); spec.Icon != nil {
		t.Errorf("sync failure for a network error has an icon %v, want the tone's own", spec.Icon)
	}
	for _, err := range []error{appshared.ErrSignInRequired, appshared.ErrAccessDenied} {
		if authIcon(err) != icons.ShieldWarning {
			t.Errorf("authIcon(%v) is not the shield", err)
		}
	}
	if authIcon(errors.New("synthetic")) != nil {
		t.Error("authIcon of an unrelated error is not nil")
	}
}

func TestPoppedReaderPlaceholderDrawsA24PxPopOutGlyphAboveItsText(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	p := newPoppedAttachment(t)
	p.h.tt.Frame()

	text, ok := p.h.tt.Find(readerPoppedPlaceholder)
	if !ok {
		t.Fatalf("no placeholder; texts %q", p.h.tt.Texts())
	}
	img := p.h.tt.Image()
	bg := img.RGBAAt(int(text.X)-20, int(text.Y+text.H/2))
	differs := func(x, y int) bool {
		got := img.RGBAAt(x, y)
		d := func(a, b uint8) int {
			if a > b {
				return int(a - b)
			}
			return int(b - a)
		}
		return d(got.R, bg.R)+d(got.G, bg.G)+d(got.B, bg.B) > 60
	}
	top, bottom := -1, -1
	for y := int(text.Y) - 60; y < int(text.Y)-2; y++ {
		for x := int(text.X+text.W/2) - 20; x < int(text.X+text.W/2)+20; x++ {
			if differs(x, y) {
				if top < 0 {
					top = y
				}
				bottom = y
				break
			}
		}
	}
	if top < 0 {
		t.Fatal("nothing is drawn above the placeholder text")
	}
	if height := bottom - top + 1; height < 17 || height > 26 {
		t.Errorf("the glyph is %d px tall, want one of 24 px", height)
	}
}

func TestEveryCommandOfTheReaderHasAnIcon(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	h, _ := readingHarness(t)
	for _, cmd := range h.view.messageCommands(h.view.mainReader) {
		if cmd.Icon == nil {
			t.Errorf("command %s has no icon, so its menu row has none", cmd.ID)
		}
	}
	if len(h.view.messageCommands(h.view.mainReader)) == 0 {
		t.Fatal("the open message has no commands")
	}
}
