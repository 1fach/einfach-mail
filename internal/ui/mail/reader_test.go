package mail

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	appaccount "einfach-mail/internal/application/account"
	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/ui/theme"
)

func TestSafeHTMLBodyBlocksRemoteImagesAndOpensOnlySafeLinks(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	rawHTML := `<h2>Quarterly Update</h2>` +
		`<p>Hello <b>team</b>, read <a href="https://mail.example.test/thread?id=1">this thread</a>.</p>` +
		`<p>Unsafe <a href="javascript:alert(1)">script link</a> and <a href="http://insecure.example.test">http link</a>.</p>` +
		`<blockquote><p>Quoted line</p></blockquote>` +
		`<ul><li>First item</li><li>Second item</li></ul>` +
		`<img src="https://tracker.example.test/pixel.png">` +
		`<script>evil_script_marker()</script>`
	msg := makeTestMessage(h.inboxRef, "html1", "Alice", "alice@example.test", "HTML Update", "Hello team", h.now.Add(-30*time.Minute), domainmail.ReadStateUnread, domainshared.None[domainmail.FollowUpFlagStatus]())
	h.cache.SeedMessage(msg, domainshared.Some(domainmail.NewMessageBody(domainmail.BodyTypeHTML, rawHTML)))

	tt := newTester(t, h.renderShell, 1280, 800)
	defer h.view.Close()
	h.waitSynced(t, tt)

	if err := tt.Click("Alice <alice@example.test>. HTML Update"); err != nil {
		t.Fatalf("open html message: %v", err)
	}
	waitMailUntil(t, tt, func() bool {
		return tt.HasText("Quarterly Update")
	}, "sanitized HTML heading rendered")

	// The body opens text-first: scripts and trackers stay stripped and
	// HTML rendering waits for an explicit opt-in.
	if !tt.HasText(textOnlyBlockedNotice) {
		t.Fatalf("expected text-only notice; texts=%q", tt.Texts())
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, "Load HTML"); !ok {
		t.Fatalf("expected Load HTML button; texts=%q", tt.Texts())
	}
	for _, forbidden := range []string{"tracker.example.test", "evil_script_marker", "javascript:alert"} {
		if tt.HasText(forbidden) {
			t.Fatalf("forbidden content %q appeared in texts=%q", forbidden, tt.Texts())
		}
	}
	for _, expected := range []string{"Quoted line", "First item", "Second item", "From: Alice <alice@example.test>", "Folder: Inbox"} {
		if !tt.HasText(expected) {
			t.Fatalf("missing expected reader text %q in %q", expected, tt.Texts())
		}
	}

	// Open safe link from inline Link or Message links menu.
	if err := tt.Click("Message links"); err != nil {
		t.Fatalf("open Message links menu: %v", err)
	}
	menu := shownMenu(tt)
	if len(menu) != 1 || menu[0] != "mail.example.test" {
		t.Fatalf("Message links menu = %v, want the host on its own row", menu)
	}
	if err := chooseMenuItem(tt, "mail.example.test"); err != nil {
		t.Fatalf("choose safe link: %v", err)
	}
	urls := tt.OpenedURLs()
	if len(urls) != 1 || urls[0] != "https://mail.example.test/thread?id=1" {
		t.Fatalf("opened URLs = %v, want [https://mail.example.test/thread?id=1]", urls)
	}

	// Inline safe link click also works.
	if err := tt.Click("this thread"); err != nil {
		t.Fatalf("click inline link: %v", err)
	}
	if got := tt.OpenedURLs(); len(got) != 2 {
		t.Fatalf("expected 2 opened URLs after inline link click, got %v", got)
	}
}

func TestCommandBarActionsAndAccessDeniedPermissionReview(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	msg1 := makeTestMessage(h.inboxRef, "m1", "Alice", "alice@example.test", "Actionable", "Preview", h.now.Add(-1*time.Hour), domainmail.ReadStateUnread, domainshared.None[domainmail.FollowUpFlagStatus]())
	msg2 := makeTestMessage(h.inboxRef, "m2", "Bob", "bob@example.test", "To Archive", "Preview 2", h.now.Add(-2*time.Hour), domainmail.ReadStateRead, domainshared.None[domainmail.FollowUpFlagStatus]())
	msg3 := makeTestMessage(h.inboxRef, "m3", "Carol", "carol@example.test", "To Junk", "Preview 3", h.now.Add(-3*time.Hour), domainmail.ReadStateRead, domainshared.None[domainmail.FollowUpFlagStatus]())
	msg4 := makeTestMessage(h.inboxRef, "m4", "Dave", "dave@example.test", "To Delete", "Preview 4", h.now.Add(-4*time.Hour), domainmail.ReadStateRead, domainshared.None[domainmail.FollowUpFlagStatus]())
	for _, m := range []domainmail.Message{msg1, msg2, msg3, msg4} {
		h.cache.SeedMessage(m, domainshared.Some(domainmail.NewMessageBody(domainmail.BodyTypeText, "Body for "+m.ID().Value())))
	}

	tt := newTester(t, h.renderShell, 1600, 800)
	defer h.view.Close()
	h.waitSynced(t, tt)

	// Open msg1 and test Read/Unread + Follow-up Flag Set/Complete/Clear.
	if err := tt.Click("Alice <alice@example.test>. Actionable"); err != nil {
		t.Fatalf("select m1: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return tt.HasText("Body for message-m1") }, "m1 opened")

	// Toggle Read -> Mark read.
	if err := tt.Click("Mark as read"); err != nil {
		t.Fatalf("click Mark as read: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return tt.HasText("Marked read") && tt.HasText("Mark as unread") }, "marked read")

	// Toggle Follow-up Flag: Flag -> Complete flag -> Clear flag (may sit in More overflow).
	clickCommandBarAction(t, tt, "Flag")
	waitMailUntil(t, tt, func() bool {
		return tt.HasText("Flagged for follow-up") && tt.HasText("Flagged")
	}, "flagged")

	clickCommandBarAction(t, tt, "Complete flag")
	waitMailUntil(t, tt, func() bool {
		return tt.HasText("Follow-up marked complete") && tt.HasText("Flag complete")
	}, "flag complete")

	clickCommandBarAction(t, tt, "Clear flag")
	waitMailUntil(t, tt, func() bool { return tt.HasText("Follow-up flag cleared") }, "flag cleared")

	// Copy to Projects.
	clickCommandBarAction(t, tt, "Copy to…")
	if err := tt.Click("Projects"); err != nil {
		t.Fatalf("select Projects in Copy picker: %v", err)
	}
	if err := tt.Click("Copy"); err != nil {
		t.Fatalf("submit Copy: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return tt.HasText("Copied to Projects.") }, "copied to Projects")

	// AccessDenied on ReadState offers Review mail permissions... -> RequestPermission(PermissionMailReadWrite).
	h.provider.SetReadStateFn = func(domainmail.ReadState) (domainmail.ReadState, error) {
		return 0, appshared.ErrAccessDenied
	}
	if err := tt.Click("Mark as unread"); err != nil {
		t.Fatalf("click Mark as unread (denied): %v", err)
	}
	waitMailUntil(t, tt, func() bool { return tt.HasText("Review mail permissions…") }, "permission review on AccessDenied")
	if err := tt.Click("Review mail permissions…"); err != nil {
		t.Fatalf("click Review mail permissions: %v", err)
	}
	if reqs := h.permissionRequests(); len(reqs) != 1 || reqs[0] != appaccount.PermissionMailReadWrite {
		t.Fatalf("permission requests = %v, want [PermissionMailReadWrite]", reqs)
	}
	h.provider.SetReadStateFn = nil

	// Move m1 to Projects.
	if err := tt.Click("Move to…"); err != nil {
		t.Fatalf("open Move picker: %v", err)
	}
	if err := tt.Click("Projects"); err != nil {
		t.Fatalf("choose Projects in Move picker: %v", err)
	}
	if err := tt.Click("Move"); err != nil {
		t.Fatalf("submit Move: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return tt.HasText("Moved to Projects.") }, "moved to Projects")

	// Open m2 and Archive.
	if err := tt.Click("Bob <bob@example.test>. To Archive"); err != nil {
		t.Fatalf("select m2: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return tt.HasText("Body for message-m2") }, "m2 opened")
	clickCommandBarAction(t, tt, "Archive")
	waitMailUntil(t, tt, func() bool { return tt.HasText("Moved to Archive.") }, "archived m2")

	// Open m3 and Mark as junk (may sit in More overflow).
	if err := tt.Click("Carol <carol@example.test>. To Junk"); err != nil {
		t.Fatalf("select m3: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return tt.HasText("Body for message-m3") }, "m3 opened")
	clickCommandBarAction(t, tt, "Mark as junk")
	waitMailUntil(t, tt, func() bool { return tt.HasText("Moved to Junk Email.") }, "marked m3 junk")

	// Open m4 and Delete.
	if err := tt.Click("Dave <dave@example.test>. To Delete"); err != nil {
		t.Fatalf("select m4: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return tt.HasText("Body for message-m4") }, "m4 opened")
	if err := tt.Click("Delete"); err != nil {
		t.Fatalf("click Delete: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return tt.HasText("Moved to Deleted Items.") }, "deleted m4")
}

func TestFolderWriteSyncRequiredDisablesMessageWritesUntilSync(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	msg := makeTestMessage(h.inboxRef, "m1", "Alice", "alice@example.test", "Blocked write", "Preview", h.now.Add(-time.Hour), domainmail.ReadStateUnread, domainshared.None[domainmail.FollowUpFlagStatus]())
	h.cache.SeedMessage(msg, domainshared.Some(domainmail.NewMessageBody(domainmail.BodyTypeText, "Body")))
	h.provider.SetReadStateFn = func(domainmail.ReadState) (domainmail.ReadState, error) {
		return 0, appmail.ErrMessageUpdateOutcomeUnknown
	}

	tt := newTester(t, h.renderShell, 1600, 800)
	defer h.view.Close()
	h.waitSynced(t, tt)

	if err := tt.Click("Alice <alice@example.test>. Blocked write"); err != nil {
		t.Fatalf("select m1: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return tt.HasText("Mark as read") }, "m1 opened")

	if err := tt.Click("Mark as read"); err != nil {
		t.Fatalf("click Mark as read (unknown outcome): %v", err)
	}
	waitMailUntil(t, tt, func() bool {
		return h.view.folderWriteSyncReq && tt.HasText("A message change in this folder needs syncing.")
	}, "folderWriteSyncReq notice")

	// Mark as read button is now disabled.
	info, ok := tt.AccessByRole(ui.RoleButton, "Mark as read")
	if !ok || !info.Disabled {
		t.Fatalf("Mark as read should be disabled when FolderWriteSyncRequired=true: %+v, ok=%v", info, ok)
	}
}

func clickCommandBarAction(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	var match *ui.AccessInfo
	for _, info := range tt.AccessAll() {
		if (info.Role == ui.RoleButton || info.Role == ui.RoleToggleButton) && info.Name == label && !info.Offscreen && info.Bounds.W > 0 && info.Bounds.H > 0 {
			candidate := info
			if match == nil || candidate.Bounds.X > match.Bounds.X {
				match = &candidate
			}
		}
	}
	if match != nil {
		cx := match.Bounds.X + match.Bounds.W/2
		cy := match.Bounds.Y + match.Bounds.H/2
		tt.ClickAt(ui.Point{X: cx, Y: cy})
		tt.Frame()
		return
	}
	if err := tt.Click("More"); err != nil {
		t.Fatalf("open CommandBar overflow More for %q: %v", label, err)
	}
	if err := chooseMenuItem(tt, label); err != nil {
		t.Fatalf("choose overflow command %q: %v", label, err)
	}
}

func TestSafeHTMLFallbackAndTooLargeBodyNotices(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	// 1. Seed a message whose HTML exceeds 8 MiB (DisplayHTMLTooLarge).
	largeHTML := "<html><body>" + strings.Repeat("a", 8*1024*1024+16) + "</body></html>"
	mLarge := makeTestMessage(h.inboxRef, "large", "Alice", "alice@example.test", "Huge body", "Preview", h.now.Add(-time.Hour), domainmail.ReadStateRead, domainshared.None[domainmail.FollowUpFlagStatus]())
	h.cache.SeedMessage(mLarge, domainshared.Some(domainmail.NewMessageBody(domainmail.BodyTypeHTML, largeHTML)))

	// 2. Seed HTML <= 8 MiB raw that expands > 8 MiB sanitized (DisplayPlainTextFallback).
	// Unescaped `"` characters expand 1 byte -> 5 bytes (`&#34;`) under HTML sanitization.
	expandingHTML := "<p>Fallback marker " + strings.Repeat(`"`, 2*1024*1024) + "</p>"
	mFallback := makeTestMessage(h.inboxRef, "fallback", "Bob", "bob@example.test", "Expanded safe html", "Plain fallback", h.now.Add(-2*time.Hour), domainmail.ReadStateRead, domainshared.None[domainmail.FollowUpFlagStatus]())
	h.cache.SeedMessage(mFallback, domainshared.Some(domainmail.NewMessageBody(domainmail.BodyTypeHTML, expandingHTML)))

	tt := newTester(t, h.renderShell, 1280, 800)
	defer h.view.Close()
	h.waitSynced(t, tt)

	if err := tt.Click("Alice <alice@example.test>. Huge body"); err != nil {
		t.Fatalf("select large message: %v", err)
	}
	waitMailUntil(t, tt, func() bool {
		return tt.HasText("This message is too large to display safely.")
	}, "too-large body safety notice")

	if err := tt.Click("Bob <bob@example.test>. Expanded safe html"); err != nil {
		t.Fatalf("select fallback message: %v", err)
	}
	// Sanitizing the ~8 MiB expanding body takes about 3s under -race, and much
	// longer on a loaded machine, so the default deadline is too tight.
	waitMailUntilWithin(t, tt, 60*time.Second, func() bool {
		return tt.HasText("Rich formatting was removed. Only the beginning of this message is shown as plain text.") &&
			tt.HasText("Fallback marker")
	}, "plain-text fallback notice")
}

func TestHeaderRendersSyncButtonAndSyncAgeOnce(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	tt := newTester(t, h.renderShell, 1280, 800)
	defer h.view.Close()
	h.waitSynced(t, tt)

	// Set a completed sync checkpoint with LastSynchronizedAt so relative sync age renders.
	state, err := appmail.RestoreSyncState(appmail.SyncCheckpoint{
		Cutoff:             h.now.Add(-90 * 24 * time.Hour),
		DeltaLink:          domainshared.Some(domainmail.NewDeltaLink("https://example.test/delta")),
		LastSynchronizedAt: domainshared.Some(h.now),
		CheckpointRevision: 1,
	})
	if err != nil {
		t.Fatalf("RestoreSyncState: %v", err)
	}
	h.view.commit(func() { h.view.syncState = &state })
	tt.Frame()

	// The header strip names Sync once, by its label: the button is icon-only, and
	// no caption repeats when the folder was last synced.
	var syncTexts int
	for _, text := range tt.Texts() {
		if text == "Sync" {
			syncTexts++
		}
		if strings.Contains(text, "ago") || strings.HasPrefix(text, "Synced") {
			t.Fatalf("the header repeats the sync age in %q", text)
		}
	}
	if syncTexts != 1 {
		t.Fatalf("expected the icon-only Sync button to name itself once, got %d; texts=%q", syncTexts, tt.Texts())
	}
}

func TestReaderMoreMenuHoldsTheSecondaryActionsAndMarkAllAsRead(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	msg := makeTestMessage(h.inboxRef, "m1", "Alice", "alice@example.test", "Overflow", "Preview", h.now.Add(-time.Hour), domainmail.ReadStateRead, domainshared.None[domainmail.FollowUpFlagStatus]())
	h.cache.SeedMessage(msg, domainshared.Some(domainmail.NewMessageBody(domainmail.BodyTypeText, "Body for overflow")))

	tt := newTester(t, h.renderShell, 1000, 800)
	defer h.view.Close()
	h.waitSynced(t, tt)

	if err := tt.Click("Alice <alice@example.test>. Overflow"); err != nil {
		t.Fatalf("select message: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return tt.HasText("Body for overflow") }, "message opened")

	if err := tt.Click("More"); err != nil {
		t.Fatalf("open reader overflow: %v", err)
	}
	menu := shownMenu(tt)
	closeMenu(tt)
	if want := []string{"Copy to…", "-", markAllReadLabel}; !slices.Equal(menu, want) {
		t.Errorf("More menu = %q, want %q", menu, want)
	}
	for _, shown := range []string{"Reply", "Archive", "Delete", "Mark as unread"} {
		if slices.Contains(menu, shown) {
			t.Errorf("More menu repeats %q, which the capsules already show", shown)
		}
	}
	if err := tt.Click("Mark as unread"); err != nil {
		t.Fatalf("mark unread from the capsule: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return tt.HasText("Marked unread") }, "marked unread")
}

func TestTheReaderStripCentresItsCapsulesAndKeepsRoomWhenItWraps(t *testing.T) {
	capsules := []string{"Reply actions", "Triage actions", "Dispose actions", "More actions"}
	bounds := func(t *testing.T, tt *ui.Tester) []ui.Rect {
		t.Helper()
		boxes := make([]ui.Rect, len(capsules))
		for i, name := range capsules {
			info, ok := tt.AccessByRole(ui.RoleToolbar, name)
			if !ok {
				t.Fatalf("no %q capsule; texts=%q", name, tt.Texts())
			}
			boxes[i] = info.Bounds
		}
		return boxes
	}

	t.Run("one line", func(t *testing.T) {
		_, tt := openedHarness(t, allMailCapabilities())
		// The strip starts at the top of the pane and ends in a 1 px line.
		want := (theme.PaneHeaderHeight - 1) / 2
		for i, b := range bounds(t, tt) {
			if mid := b.Y + b.H/2; mid < want-1 || mid > want+1 {
				t.Errorf("%q is centred at y=%v, want %v", capsules[i], mid, want)
			}
		}
	})

	t.Run("wrapped", func(t *testing.T) {
		_, tt := openedHarness(t, allMailCapabilities())
		tt.Resize(480, 900)
		tt.Frame()
		boxes := bounds(t, tt)
		first, last := boxes[0], boxes[len(boxes)-1]
		if last.Y < first.Y+first.H {
			t.Fatalf("the strip did not wrap: %+v", boxes)
		}
		subject, ok := tt.AccessByRole(ui.RoleHeading, "First note")
		if !ok {
			t.Fatalf("no subject heading; texts=%q", tt.Texts())
		}
		stripBottom := subject.Bounds.Y - theme.SpaceM
		if above, below := first.Y, stripBottom-(last.Y+last.H); above < theme.SpaceS || below < theme.SpaceS {
			t.Errorf("room above = %v and below = %v, want at least %v", above, below, theme.SpaceS)
		}
	})
}
