package mail

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/application/applicationtest"
	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/ui/theme"
)

// B1: the row menu must not take the focus or ask for frames while it is open,
// or the keyboard cannot drive it.
func TestRowMenuIsDrivenByTheKeyboardAndTheRowKeepsNoFocusAndNoRedraw(t *testing.T) {
	h, tt := openedHarness(t, allMailCapabilities())
	if err := tt.RightClick(rowFirst); err != nil {
		t.Fatalf("right-click: %v", err)
	}
	for range 5 {
		tt.Frame()
	}
	if tt.Focused(rowFirst) {
		t.Error("the row holds the focus while its menu is open")
	}
	if tt.FrameRequested() {
		t.Error("the window keeps asking for frames while the row menu is open")
	}
	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyEnter)
	waitMailUntil(t, tt, func() bool { return h.view.composer != nil && h.view.composer.open }, "Reply, the first item, to open the composer")
}

// B2: in a compact window the list stays on screen, so the menu stays open.
func TestRowMenuStaysOpenInACompactWindowAndDoesNotJumpToTheReader(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	none := domainshared.None[domainmail.FollowUpFlagStatus]()
	for i, name := range []string{"First note", "Second note"} {
		id := []string{"m1", "m2"}[i]
		msg := makeTestMessage(h.inboxRef, id, "Alice", "alice@example.test", name, "Preview", h.now.Add(-time.Duration(i+1)*time.Hour), domainmail.ReadStateUnread, none)
		h.cache.SeedMessage(msg, domainshared.Some(domainmail.NewMessageBody(domainmail.BodyTypeText, "Body for "+id)))
	}
	tt := newTester(t, h.renderShell, 640, 720)
	t.Cleanup(h.view.Close)
	h.waitSynced(t, tt)

	if err := tt.RightClick(rowSecond); err != nil {
		t.Fatalf("right-click: %v", err)
	}
	waitMailUntil(t, tt, func() bool {
		return h.view.detail.kind == detailOpened && h.view.detail.opened.Message().ID().Value() == "message-m2"
	}, "the right-clicked message to open")
	if h.view.compactPane != compactPaneList {
		t.Errorf("compactPane = %v, want the list while the menu shows", h.view.compactPane)
	}
	if menu := shownMenu(tt); !slices.Contains(menu, "Reply") || !slices.Contains(menu, "Delete") {
		t.Errorf("the menu after the message opened = %q, want its commands", menu)
	}
	closeMenu(tt)
}

// B3: a classification move whose cache update failed is a needs-sync notice.
func TestAClassificationMoveWithAFailedCacheUpdateStaysAnInlineBanner(t *testing.T) {
	h := newClassificationHarness(t, fullCaps())
	h.cache.Fail("SetMessageInferenceClassification", errors.New("cache unavailable"))
	h.open(t, focusedRow, "message-f1")
	h.clickButton(t, "Move to Other")
	const want = "Moved to Other. Sync this folder to update the encrypted cache."
	waitMailUntil(t, h.tt, func() bool { return h.tt.HasText(want) }, "the needs-sync notice")
	if h.view.detail.kind != detailClassificationCompleted {
		t.Errorf("detail = %v, want the inline completed notice", h.view.detail.kind)
	}
	h.tt.Advance(60 * time.Second)
	if !h.tt.HasText(want) {
		t.Errorf("the needs-sync notice went by itself; texts=%q", h.tt.Texts())
	}
	if statusToastShown(h.tt) {
		t.Error("the needs-sync notice is a toast")
	}
}

// Nit 1: Options picks its folder, so its items judge the folder on screen.
func TestOptionsOfAnotherFolderPicksItAndNeverClaimsASyncIsMissing(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	tt := newTester(t, h.renderShell, 1600, 900)
	t.Cleanup(h.view.Close)
	h.waitSynced(t, tt)

	if err := tt.Click("Options for Sent Items"); err != nil {
		t.Fatalf("open Options: %v", err)
	}
	if h.view.selectedFolder == nil || *h.view.selectedFolder != h.sentRef {
		t.Fatalf("Options did not pick its folder: %v", h.view.selectedFolder)
	}
	closeMenu(tt)
	waitMailUntil(t, tt, func() bool { return h.view.syncStatus == syncUpToDate && !h.view.folderWriteSyncReq }, "the picked folder to sync")
	if err := tt.Click("Options for Sent Items"); err != nil {
		t.Fatalf("reopen Options: %v", err)
	}
	if err := chooseMenuItem(tt, markAllReadLabel); err != nil {
		t.Errorf("Mark all as read on the synced folder in view: %v", err)
	}
}

// Nit 2: the compact reader keeps the sidebar toggle beside Back.
func TestCompactReaderKeepsTheSidebarToggleBesideBack(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	withSidebarToggle(h)
	msg := makeTestMessage(h.inboxRef, "m1", "Alice", "alice@example.test", "First note", "Preview", h.now.Add(-time.Hour), domainmail.ReadStateUnread, domainshared.None[domainmail.FollowUpFlagStatus]())
	h.cache.SeedMessage(msg, domainshared.Some(domainmail.NewMessageBody(domainmail.BodyTypeText, "Body for m1")))
	tt := newTester(t, h.renderShell, 640, 720)
	t.Cleanup(h.view.Close)
	h.waitSynced(t, tt)
	if _, ok := accessNamed(tt, testToggleLabel); !ok {
		t.Fatal("the compact list has no sidebar toggle")
	}
	if err := tt.Click(rowFirst); err != nil {
		t.Fatalf("open: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return h.view.compactPane == compactPaneReader && tt.HasText("Body for m1") }, "the compact reader")
	toggle, ok := accessNamed(tt, testToggleLabel)
	if !ok {
		t.Fatalf("the compact reader has no sidebar toggle; texts=%q", tt.Texts())
	}
	back, ok := accessNamed(tt, "Back to messages")
	if !ok || toggle.Bounds.X >= back.Bounds.X {
		t.Errorf("the toggle (x=%v) is not left of Back (%+v)", toggle.Bounds.X, back.Bounds)
	}
}

// Nit 3: sign-in and needs-sync notices stay as inline banners.
func TestFolderNoticesThatNeedTheUserStayInlineBanners(t *testing.T) {
	withReview := allMailCapabilities()
	// Without the permission review, only persistentFailure keeps an access
	// denied notice inline.
	noReview := domainaccount.NewCapabilities(
		domainaccount.NewMailCapabilities(domainaccount.MailActionMoveFolder),
		domainaccount.ViewOnlyCalendarCapabilities(),
	)
	for name, tc := range map[string]struct {
		caps domainaccount.Capabilities
		err  error
	}{
		"sign-in required":         {withReview, errors.Join(errors.New("rejected"), appshared.ErrSignInRequired)},
		"access denied no review":  {noReview, errors.Join(errors.New("rejected"), appshared.ErrAccessDenied)},
		"folder list changed":      {withReview, appmail.ErrFolderHierarchyChanged},
		"outcome unknown on write": {withReview, appmail.ErrMessageUpdateOutcomeUnknown},
	} {
		t.Run(name, func(t *testing.T) {
			h := newMailTestHarness(t, tc.caps)
			tt := newTester(t, h.renderShell, 1600, 900)
			t.Cleanup(h.view.Close)
			h.waitSynced(t, tt)
			h.view.commit(func() { h.view.setFolderBannerFromErr(tc.err) })
			tt.Frame()
			if name == "access denied no review" && h.view.folderFeedbackPerm {
				t.Fatal("the harness offers a permission review, so it proves nothing about the inline rule")
			}
			msg := h.view.folderFeedbackMsg
			if msg == "" {
				t.Fatal("no folder notice was set")
			}
			tt.Advance(60 * time.Second)
			if !tt.HasText(msg) {
				t.Errorf("the notice %q went by itself", msg)
			}
			if statusToastShown(tt) {
				t.Error("the notice is a toast")
			}
		})
	}
}

// N2: a folder change the server confirms replaces an earlier notice that
// stayed inline, so its success is a toast and not a stuck banner.
func TestAConfirmedFolderChangeAfterAPersistentFolderErrorIsAToast(t *testing.T) {
	serveAlphaAsBeta := func(h *mailTestHarness, ref domainmail.FolderReference, parent *domainmail.FolderReference) {
		h.provider.FolderWriteFn = func(domainshared.AccountID) (domainmail.FolderReference, error) {
			for i, f := range h.provider.Folders {
				if f.Reference() == ref {
					h.provider.Folders[i] = makeTestFolder(ref, parent, "Beta", domainshared.None[domainmail.FolderKind](), 0)
				}
			}
			return ref, nil
		}
	}
	for _, tc := range []struct {
		name, notice string
		run          func(*testing.T, *mailTestHarness, *ui.Tester)
		done         func(*mailTestHarness) bool
	}{
		{"create", "Folder created.", func(t *testing.T, h *mailTestHarness, tt *ui.Tester) {
			created := applicationtest.FolderRef(h.accountID, "work")
			work := makeTestFolder(created, nil, "Work", domainshared.None[domainmail.FolderKind](), 0)
			h.provider.FolderWriteFn = func(domainshared.AccountID) (domainmail.FolderReference, error) {
				h.provider.Folders = append(h.provider.Folders, work)
				return created, nil
			}
			if err := tt.Click("New folder…"); err != nil {
				t.Fatal(err)
			}
			if err := tt.Click("Folder name"); err != nil {
				t.Fatal(err)
			}
			tt.Type("Work")
			if err := tt.Click("Create"); err != nil {
				t.Fatal(err)
			}
		}, func(h *mailTestHarness) bool { return !h.view.folderCreate.open }},
		{"rename", "Folder renamed.", func(t *testing.T, h *mailTestHarness, tt *ui.Tester) {
			serveAlphaAsBeta(h, h.nestedRef, &h.customRef)
			if err := tt.Click("Options for Alpha"); err != nil {
				t.Fatal(err)
			}
			if err := chooseMenuItem(tt, "Rename…"); err != nil {
				t.Fatal(err)
			}
			h.view.commit(func() { h.view.folderRename.name = "Beta" })
			tt.Frame()
			if err := tt.Click("Rename"); err != nil {
				t.Fatal(err)
			}
		}, func(h *mailTestHarness) bool { return !h.view.folderRename.open }},
		{"move", "Folder moved.", func(t *testing.T, h *mailTestHarness, tt *ui.Tester) {
			serveAlphaAsBeta(h, h.nestedRef, &h.inboxRef)
			chooseFolderMenuItem(t, tt, "Alpha", "Move…")
			waitMailUntil(t, tt, func() bool { return h.view.folderMove.status == folderMutReady }, "the move candidates")
			if err := tt.Click("Move"); err != nil {
				t.Fatal(err)
			}
		}, func(h *mailTestHarness) bool { return !h.view.folderMove.open }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newMailTestHarness(t, allMailCapabilities())
			tt := newTester(t, h.renderShell, 1280, 800)
			t.Cleanup(h.view.Close)
			h.waitSynced(t, tt)
			h.view.commit(func() {
				h.view.setFolderBannerFromErr(errors.Join(errors.New("rejected"), appshared.ErrSignInRequired))
			})
			tt.Frame()
			if !h.view.folderFeedbackPersist {
				t.Fatal("the earlier folder error is not persistent")
			}
			tc.run(t, h, tt)
			waitMailUntil(t, tt, func() bool { return tc.done(h) && tt.HasText(tc.notice) }, tc.notice)
			if h.view.folderFeedbackPersist {
				t.Error("the success kept the earlier notice persistent")
			}
			waitMailUntil(t, tt, statusToastShownFn(tt), "the success toast")
			tt.Advance(60 * time.Second)
			if tt.HasText(tc.notice) {
				t.Errorf("the success %q is stuck on the screen", tc.notice)
			}
		})
	}
}

func TestAFolderHierarchyChangeFoundWhileMovingStaysAnInlineBanner(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	tt := newTester(t, h.renderShell, 1600, 900)
	t.Cleanup(h.view.Close)
	h.waitSynced(t, tt)
	// The server's folder list no longer matches the cache the dialog would use.
	h.provider.Hierarchy = func() (appmail.FolderHierarchySnapshot, error) {
		return appmail.FolderHierarchySnapshot{}, appmail.ErrFolderHierarchyChanged
	}
	chooseFolderMenuItem(t, tt, "Alpha", "Move…")
	waitMailUntil(t, tt, func() bool { return h.view.folderMove.needsSync }, "the move to learn the list is stale")
	tt.Frame()
	tt.Advance(60 * time.Second)
	if !tt.HasText(mailErrorMessage(appmail.ErrFolderHierarchyChanged)) {
		t.Errorf("the explanation went by itself; texts=%q", tt.Texts())
	}
	if statusToastShown(tt) {
		t.Error("the stale-list notice is a toast")
	}
}

func TestADownloadRefusedForSignInStaysAnInlineBannerWhileOtherFailuresToast(t *testing.T) {
	h, tt, files, att, _ := attachmentReaderHarness(t, "report.txt", "text/plain", []byte("harmless notes"))
	files.setSavePath("/tmp/report.txt")
	h.provider.DownloadAttachmentFn = func(domainmail.FolderReference, domainshared.MessageID, domainmail.AttachmentID) ([]byte, error) {
		return nil, appshared.ErrSignInRequired
	}
	h.view.commit(func() { h.view.startSaveAttachment(att) })
	const want = "Sign-in is required before downloading attachments."
	waitMailUntil(t, tt, func() bool { return tt.HasText(want) }, "the sign-in notice")
	tt.Advance(60 * time.Second)
	if !tt.HasText(want) {
		t.Error("the sign-in notice went by itself")
	}
	if statusToastShown(tt) {
		t.Error("the sign-in notice is a toast")
	}
}

// Nit 4: a row whose message failed to open says so.
func TestRowMenuOfAMessageThatFailedToOpenSaysSo(t *testing.T) {
	h, tt := openedHarness(t, allMailCapabilities())
	h.view.commit(func() {
		h.view.resetDetail(messageDetailState{kind: detailFailed, messageID: h.view.detail.opened.Message().ID(), err: errors.New("unavailable")})
	})
	tt.Frame()
	if err := tt.RightClick(rowFirst); err != nil {
		t.Fatalf("right-click: %v", err)
	}
	menu := shownMenu(tt)
	closeMenu(tt)
	if !slices.Equal(menu, []string{openFailedLabel}) {
		t.Errorf("menu = %q, want only %q", menu, openFailedLabel)
	}
}

// M09: with a mail update in flight the row menu opens nothing and offers
// nothing, and no command reaches the message that is still open.
func TestRowMenuOfAnotherRowOffersNoCommandOfTheStaleOpenMessage(t *testing.T) {
	h, tt := openedHarness(t, allMailCapabilities())
	release := make(chan struct{})
	h.provider.SetReadStateFn = func(domainmail.ReadState) (domainmail.ReadState, error) {
		<-release
		return domainmail.ReadStateRead, nil
	}
	t.Cleanup(func() { close(release) })
	clickCommandBarAction(t, tt, "Mark as read")
	waitMailUntil(t, tt, h.view.messageUpdateInProgress, "the update to be in flight")

	rect, ok := tt.Find("Second note")
	if !ok {
		t.Fatalf("the second row is not shown; texts=%q", tt.Texts())
	}
	tt.RightClickAt(ui.Point{X: rect.X + rect.W/2, Y: rect.Y + rect.H/2})
	menu := shownMenu(tt)
	closeMenu(tt)
	if !slices.Equal(menu, []string{"Opening…"}) {
		t.Errorf("menu = %q, want only the disabled waiting item", menu)
	}
	if h.view.detail.opened.Message().ID().Value() != "message-m1" {
		t.Error("the row menu changed the open message during an update")
	}
}

// emptyDeletedCaps is every folder action, Empty folder and Empty Deleted Items
// both, so a menu that wrongly offered the first on Deleted Items would show it.
func emptyDeletedCaps() domainaccount.Capabilities {
	var actions []domainaccount.MailAction
	for a := domainaccount.MailActionSetReadState; a <= domainaccount.MailActionMoveFolder; a++ {
		actions = append(actions, a)
	}
	actions = append(actions, domainaccount.MailActionDeleteFolder, domainaccount.MailActionEmptyFolder, domainaccount.MailActionEmptyDeletedItems)
	return domainaccount.NewCapabilities(
		domainaccount.NewMailCapabilities(actions...),
		domainaccount.ViewOnlyCalendarCapabilities(),
	).WithWritePermissionReview()
}

// M03: Deleted Items is emptied by its own item, never by Empty folder.
func TestDeletedItemsMenuOffersEmptyDeletedItemsAndNotEmptyFolder(t *testing.T) {
	h := newMailTestHarness(t, emptyDeletedCaps())
	tt := newTester(t, h.renderShell, 1600, 900)
	t.Cleanup(h.view.Close)
	h.waitSynced(t, tt)
	if err := tt.RightClick("Deleted Items"); err != nil {
		t.Fatalf("right-click: %v", err)
	}
	menu := shownMenu(tt)
	closeMenu(tt)
	if want := []string{markAllReadLabel, "-", emptyDeletedMenuLabel}; !slices.Equal(menu, want) {
		t.Errorf("Deleted Items menu = %q, want %q", menu, want)
	}
}

// M06: the folder items that destroy mail are drawn in the danger color.
func TestDeleteFolderAndEmptyDeletedItemsAreDrawnInTheDangerColor(t *testing.T) {
	p := theme.Light()
	for _, tc := range []struct {
		folder, item string
		caps         domainaccount.Capabilities
	}{
		{"Alpha", folderDeleteMenuLabel, allMailCapabilities()},
		{"Deleted Items", emptyDeletedMenuLabel, emptyDeletedCaps()},
	} {
		h := newMailTestHarness(t, tc.caps)
		tt := newTester(t, h.renderShell, 1600, 900)
		t.Cleanup(h.view.Close)
		h.waitSynced(t, tt)
		if err := tt.RightClick(tc.folder); err != nil {
			t.Fatalf("right-click %s: %v", tc.folder, err)
		}
		h.waitFolderOpened(t, tt)
		rect, ok := tt.Find(tc.item)
		if !ok {
			t.Fatalf("%q is not in the %s menu; texts=%q", tc.item, tc.folder, tt.Texts())
		}
		if !hasColorIn(tt, rect, p.Danger.Base, 40) {
			t.Errorf("%q in the %s menu is not drawn in the danger color", tc.item, tc.folder)
		}
		if rect, ok := tt.Find(markAllReadLabel); ok && hasColorIn(tt, rect, p.Danger.Base, 40) {
			t.Errorf("%q is drawn in the danger color", markAllReadLabel)
		}
		closeMenu(tt)
	}
}

// M14: More's Mark all as read waits for a finished sync like the folder menu's.
func TestMoreMenuMarkAllAsReadIsDisabledUntilTheFolderIsSynced(t *testing.T) {
	h, tt := openedHarness(t, allMailCapabilities())
	h.view.commit(func() { h.view.syncStatus = syncFailed })
	tt.Frame()
	if err := tt.Click("More"); err != nil {
		t.Fatalf("open More: %v", err)
	}
	err := chooseMenuItem(tt, markAllReadLabel)
	if err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Errorf("Mark all as read without a finished sync = %v, want a disabled item", err)
	}
	closeMenu(tt)
	if h.view.confirmFolderRead {
		t.Error("the disabled item asked to mark the folder read")
	}
}

// M22: a Links menu left open on one message must not hide the pill on the next.
func TestLinksOpenFlagResetsWhenTheNextMessageHasNoLinksButton(t *testing.T) {
	h, tt := htmlLinksHarness(t, 3)
	plain := makeTestMessage(h.inboxRef, "plain", "Bob", "bob@example.test", "Plain", "Preview", h.now.Add(-2*time.Hour), domainmail.ReadStateRead, domainshared.None[domainmail.FollowUpFlagStatus]())
	h.cache.SeedMessage(plain, domainshared.Some(domainmail.NewMessageBody(domainmail.BodyTypeText, "Plain body")))
	h.view.commit(func() { h.view.messages = append(h.view.messages, plain) })
	linksID := h.view.detail.opened.Message().ID()

	if err := tt.Click("Message links"); err != nil {
		t.Fatalf("open Links: %v", err)
	}
	if !h.view.linksOpen.Peek() {
		t.Fatal("the open menu is not recorded")
	}
	h.view.commit(func() { h.view.openMessage(plain.ID()) })
	waitMailUntil(t, tt, func() bool { return tt.HasText("Plain body") }, "the plain message")
	if h.view.linksOpen.Peek() {
		t.Error("linksOpen stayed set on a message with no Links button")
	}
	closeMenu(tt)
	h.view.commit(func() { h.view.openMessage(linksID) })
	waitMailUntil(t, tt, func() bool { return tt.HasText("link 001") }, "the links message again")
	hoverText(t, tt, "link 001")
	if !linkPillShown(tt, "site001.example.test") {
		t.Errorf("the link pill is hidden after the menu was left open on another message; texts=%q", tt.Texts())
	}
}

// M30: the saved toast offers Show in folder and it works.
func TestSavedAttachmentToastOffersShowInFolderAndRunsIt(t *testing.T) {
	h, tt, files, att, _ := attachmentReaderHarness(t, "report.txt", "text/plain", []byte("harmless notes"))
	files.setSavePath("/tmp/report.txt")
	h.view.commit(func() { h.view.startSaveAttachment(att) })
	waitMailUntil(t, tt, func() bool { return tt.HasText("Attachment saved.") }, "the saved toast")
	var toast ui.AccessInfo
	found := false
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleStatus && strings.Contains(info.Name, "Attachment saved.") {
			toast, found = info, true
		}
	}
	if !found {
		t.Fatalf("no status toast; texts=%q", tt.Texts())
	}
	var action *ui.AccessInfo
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleButton && info.Name == showInFolderLabel &&
			info.Bounds.Y >= toast.Bounds.Y && info.Bounds.Y+info.Bounds.H <= toast.Bounds.Y+toast.Bounds.H {
			candidate := info
			action = &candidate
		}
	}
	if action == nil {
		t.Fatalf("the saved toast has no %q action", showInFolderLabel)
	}
	tt.ClickAt(ui.Point{X: action.Bounds.X + action.Bounds.W/2, Y: action.Bounds.Y + action.Bounds.H/2})
	waitMailUntil(t, tt, func() bool { return files.revealedCount() == 1 }, "the folder to be shown")
}

// M46b: only a complete empty is a toast. A partial or refused one stays inline.
func TestOnlyAFullyEmptiedFolderIsAToast(t *testing.T) {
	for name, tc := range map[string]struct {
		tone  theme.Tone
		alert bool
		toast bool
	}{
		"complete":      {theme.ToneSuccess, false, true},
		"partial":       {theme.ToneWarning, false, false},
		"refused":       {theme.ToneError, false, false},
		"alert success": {theme.ToneSuccess, true, false},
	} {
		t.Run(name, func(t *testing.T) {
			h := newMailTestHarness(t, allMailCapabilities())
			tt := newTester(t, h.renderShell, 1600, 900)
			t.Cleanup(h.view.Close)
			h.waitSynced(t, tt)
			const msg = "Synthetic empty result."
			h.view.commit(func() {
				h.view.emptyDeleted.notice = emptyDeletedNotice{
					kind: writeConfirmed, folder: *h.view.selectedFolder, message: msg, tone: tc.tone, alert: tc.alert,
				}
			})
			tt.Frame()
			if got := statusToastShown(tt); got != tc.toast {
				t.Errorf("toast shown = %v, want %v", got, tc.toast)
			}
			tt.Advance(60 * time.Second)
			if !tc.toast && !tt.HasText(msg) {
				t.Error("the inline banner went by itself")
			}
		})
	}
}
