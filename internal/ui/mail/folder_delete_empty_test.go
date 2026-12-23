package mail

import (
	"slices"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/application/applicationtest"
	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

// accessNamed finds a control by its accessible name whatever its role: an
// enabled Options button is a menu button, a disabled one a plain button.
func accessNamed(tt *ui.Tester, name string) (ui.AccessInfo, bool) {
	for _, info := range tt.AccessAll() {
		if info.Name == name {
			return info, true
		}
	}
	return ui.AccessInfo{}, false
}

// openFolderMenu opens the Options menu of the folder row and returns its items.
func openFolderMenu(t *testing.T, tt *ui.Tester, folder string) []string {
	t.Helper()
	if err := tt.Click("Options for " + folder); err != nil {
		t.Fatalf("open options for %s: %v", folder, err)
	}
	return shownMenu(tt)
}

// folderMenuOffers reports whether the folder's Options menu lists item. A folder
// without an Options button offers nothing.
func folderMenuOffers(t *testing.T, tt *ui.Tester, folder, item string) bool {
	t.Helper()
	if _, ok := accessNamed(tt, "Options for "+folder); !ok {
		return false
	}
	items := openFolderMenu(t, tt, folder)
	closeMenu(tt)
	return slices.Contains(items, item)
}

func chooseFolderMenuItem(t *testing.T, tt *ui.Tester, folder, item string) {
	t.Helper()
	openFolderMenu(t, tt, folder)
	// Opening the menu opens the folder, whose sync disables the item meanwhile.
	waitMailUntil(t, tt, func() bool { return menuItemEnabled(tt, item) }, item+" to be enabled")
	if err := chooseMenuItem(tt, item); err != nil {
		t.Fatalf("choose %q for %s: %v", item, folder, err)
	}
}

// addFolderBelowDeletedItems makes the account hold a folder inside Deleted Items.
func (h *mailTestHarness) addFolderBelowDeletedItems(name string) {
	ref := applicationtest.FolderRef(h.accountID, "trashed")
	folder := makeTestFolder(ref, &h.deletedRef, name, domainshared.None[domainmail.FolderKind](), 0)
	h.provider.Folders = append(h.provider.Folders, folder)
	h.cache.SeedFolders(h.provider.Folders...)
}

func TestFolderOptionsMenuOffersOnlyWhatTheFolderAndAccountAllow(t *testing.T) {
	tests := []struct {
		name   string
		caps   domainaccount.Capabilities
		folder string
		want   []string // nil: no Options button
	}{
		{"custom folder, every capability", allMailCapabilities(), "Alpha",
			[]string{"Rename…", "Move…", markAllReadLabel, "-", emptyFolderMenuLabel, folderDeleteMenuLabel}},
		{"built-in folder keeps its name and place and cannot be deleted", allMailCapabilities(), "Inbox",
			[]string{markAllReadLabel, "-", emptyFolderMenuLabel}},
		{"Deleted Items has its own Empty command", fullCaps(), "Deleted Items",
			[]string{markAllReadLabel, "-", emptyDeletedMenuLabel}},
		{"folder inside Deleted Items is already deleted", allMailCapabilities(), "Old",
			[]string{"Rename…", "Move…", markAllReadLabel, "-", emptyFolderMenuLabel}},
		{"account without the new capabilities", capsWithoutFolderDeleteAndEmpty(), "Alpha",
			[]string{"Rename…", "Move…"}},
		{"account that cannot rename or move", capsOnly(domainaccount.MailActionDeleteFolder), "Alpha",
			[]string{folderDeleteMenuLabel}},
		{"account that can only empty", capsOnly(domainaccount.MailActionEmptyFolder), "Alpha",
			[]string{emptyFolderMenuLabel}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := newMailTestHarness(t, tc.caps)
			h.addFolderBelowDeletedItems("Old")
			tt := newTester(t, h.renderShell, 1280, 800)
			defer h.view.Close()
			h.waitSynced(t, tt)

			if tc.want == nil {
				waitMailUntil(t, tt, func() bool {
					_, ok := accessNamed(tt, "Options for Inbox")
					return ok
				}, "the folder list with its options")
				if _, ok := accessNamed(tt, "Options for "+tc.folder); ok {
					t.Fatalf("%s offers an Options menu, want none", tc.folder)
				}
				return
			}
			if got := openFolderMenu(t, tt, tc.folder); !slices.Equal(got, tc.want) {
				t.Fatalf("menu = %q, want %q", got, tc.want)
			}
		})
	}
}

func capsOnly(actions ...domainaccount.MailAction) domainaccount.Capabilities {
	return domainaccount.NewCapabilities(domainaccount.NewMailCapabilities(actions...), domainaccount.ViewOnlyCalendarCapabilities())
}

func capsWithoutFolderDeleteAndEmpty() domainaccount.Capabilities {
	return capsOnly(domainaccount.MailActionRenameFolder, domainaccount.MailActionMoveFolder)
}

func TestDeleteFolderConfirmationDefaultsToCancelAndEscapeKeepsTheFolder(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	tt := newTester(t, h.renderShell, 1280, 800)
	defer h.view.Close()
	h.waitSynced(t, tt)

	chooseFolderMenuItem(t, tt, "Alpha", folderDeleteMenuLabel)
	for _, want := range []string{folderDeleteTitle, "move to Deleted Items", "recover them"} {
		if !tt.HasText(want) {
			t.Fatalf("the confirmation does not say %q; texts=%q", want, tt.Texts())
		}
	}
	if !hasCommand(tt, "Cancel") || !hasCommand(tt, folderDeleteConfirmLabel) {
		t.Fatal("the dialog must offer Cancel and the destructive button")
	}
	if h.provider.Count("DeleteFolder") != 0 {
		t.Fatal("opening the dialog sent a request")
	}
	tt.Key(0, ui.KeyEnter)
	waitMailUntil(t, tt, func() bool { return !tt.HasText(folderDeleteTitle) }, "dialog closed")
	chooseFolderMenuItem(t, tt, "Alpha", folderDeleteMenuLabel)
	tt.Key(0, ui.KeyEscape)
	waitMailUntil(t, tt, func() bool { return !tt.HasText(folderDeleteTitle) }, "dialog closed by Escape")
	if got := h.provider.Count("DeleteFolder"); got != 0 {
		t.Fatalf("a dismissed dialog sent %d deletes", got)
	}
}

func TestDeleteFolderConfirmedSendsOneRequestAndSelectionFallsBackToTheInbox(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	h.provider.DeleteFolderFn = func() error {
		h.provider.Folders = slices.DeleteFunc(slices.Clone(h.provider.Folders), func(f domainmail.Folder) bool {
			return f.Reference() == h.nestedRef
		})
		return nil
	}
	tt := newTester(t, h.renderShell, 1280, 800)
	defer h.view.Close()
	h.waitSynced(t, tt)
	if err := tt.Click("Alpha"); err != nil {
		t.Fatal(err)
	}
	waitMailUntil(t, tt, func() bool { return h.view.selectedFolder != nil && *h.view.selectedFolder == h.nestedRef }, "Alpha selected")

	chooseFolderMenuItem(t, tt, "Alpha", folderDeleteMenuLabel)
	clickDialogButton(t, tt, folderDeleteConfirmLabel)

	waitMailUntil(t, tt, func() bool { return tt.HasText(folderDeletedMsg) }, "the confirmation notice")
	if got := h.provider.Count("DeleteFolder"); got != 1 {
		t.Fatalf("DeleteFolder requests = %d, want 1", got)
	}
	if h.view.selectedFolder == nil || *h.view.selectedFolder != h.inboxRef {
		t.Fatalf("selected folder = %v, want the Inbox after the selected folder was deleted", h.view.selectedFolder)
	}
	if _, ok := accessNamed(tt, "Options for Alpha"); ok {
		t.Fatal("the deleted folder is still listed")
	}
}

func TestDeleteFolderUncertainOutcomeBlocksUntilSyncAndIsNeverRetried(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	h.provider.DeleteFolderFn = func() error { return appmail.ErrFolderWriteOutcomeUnknown }
	tt := newTester(t, h.renderShell, 1280, 800)
	defer h.view.Close()
	h.waitSynced(t, tt)

	chooseFolderMenuItem(t, tt, "Alpha", folderDeleteMenuLabel)
	clickDialogButton(t, tt, folderDeleteConfirmLabel)

	waitMailUntil(t, tt, func() bool { return tt.HasText(folderDeleteUnknownMsg) }, "the recovery notice")
	if h.view.writeRecovery != recoveryFolderDeleteOutcomeUnknown {
		t.Fatalf("writeRecovery = %v, want the delete outcome unknown", h.view.writeRecovery)
	}
	if info, ok := accessNamed(tt, "Options for Alpha"); !ok || !info.Disabled {
		t.Fatal("folder commands must stay disabled until a sync reconciles the delete")
	}
	if got := h.provider.Count("DeleteFolder"); got != 1 {
		t.Fatalf("DeleteFolder requests = %d, want exactly 1", got)
	}
}

func TestDeleteFolderAccessDeniedOffersPermissionReview(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	h.provider.DeleteFolderFn = func() error { return appshared.ErrAccessDenied }
	tt := newTester(t, h.renderShell, 1280, 800)
	defer h.view.Close()
	h.waitSynced(t, tt)

	chooseFolderMenuItem(t, tt, "Alpha", folderDeleteMenuLabel)
	clickDialogButton(t, tt, folderDeleteConfirmLabel)

	waitMailUntil(t, tt, func() bool { return tt.HasText("Review permissions…") }, "the permission review prompt")
	if h.view.writeRecovery != recoveryNone {
		t.Fatalf("a definite failure set recovery %v", h.view.writeRecovery)
	}
}

func TestEmptyFolderConfirmationStatesTheStakesAndCancelSendsNothing(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	tt := newTester(t, h.renderShell, 1280, 800)
	defer h.view.Close()
	h.waitSynced(t, tt)

	chooseFolderMenuItem(t, tt, "Projects", emptyFolderMenuLabel)
	for _, want := range []string{emptyFolderTitle, "moves to Deleted Items", "Subfolders stay where they are."} {
		if !tt.HasText(want) {
			t.Fatalf("the confirmation does not say %q; texts=%q", want, tt.Texts())
		}
	}
	tt.Key(0, ui.KeyEscape)
	waitMailUntil(t, tt, func() bool { return !tt.HasText(emptyFolderTitle) }, "dialog closed")
	if got := h.provider.Count("EmptyFolderToDeletedItems"); got != 0 {
		t.Fatalf("a dismissed dialog sent %d empties", got)
	}
}

func TestEmptyFolderConfirmedSendsOneRequestAndKeepsDeletedItemsBlocked(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	tt := newTester(t, h.renderShell, 1280, 800)
	defer h.view.Close()
	h.waitSynced(t, tt)

	chooseFolderMenuItem(t, tt, "Projects", emptyFolderMenuLabel)
	clickDialogButton(t, tt, emptyFolderConfirmLabel)

	waitMailUntil(t, tt, func() bool { return tt.HasText("Folder emptied.") }, "the result notice")
	if got := h.provider.Count("EmptyFolderToDeletedItems"); got != 1 {
		t.Fatalf("EmptyFolderToDeletedItems requests = %d, want 1", got)
	}
	if !h.cache.WriteMarker(h.deletedRef) {
		t.Fatal("Deleted Items must stay blocked until a sync lists the moved messages")
	}
	if h.cache.WriteMarker(h.customRef) {
		t.Fatal("the emptied folder must be writable again")
	}
}

func TestEmptyFolderFailuresAreNamedAndNeverRetried(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want string
	}{
		{"read receipt risk", appmail.ErrReadReceiptRisk, "Nothing moved. At least one unread message asks for a read receipt"},
		{"too large", &appmail.EmptyFolderTooLargeError{Limit: 5000}, "more than 5000 messages"},
		{"uncertain", appmail.ErrEmptyFolderOutcomeUnknown, emptyFolderUnknown},
		{"access denied offers review", appshared.ErrAccessDenied, "Review permissions…"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := newMailTestHarness(t, allMailCapabilities())
			h.provider.EmptyToDeletedFn = func() (appmail.EmptyFolderReport, error) {
				return appmail.EmptyFolderReport{}, tc.err
			}
			tt := newTester(t, h.renderShell, 1280, 800)
			defer h.view.Close()
			h.waitSynced(t, tt)

			chooseFolderMenuItem(t, tt, "Projects", emptyFolderMenuLabel)
			clickDialogButton(t, tt, emptyFolderConfirmLabel)

			waitMailUntil(t, tt, func() bool { return tt.HasText(tc.want) }, "the failure notice")
			if got := h.provider.Count("EmptyFolderToDeletedItems"); got != 1 {
				t.Fatalf("EmptyFolderToDeletedItems requests = %d, want exactly 1", got)
			}
		})
	}
}

func TestEmptyFolderNoticeOfAnUnsettledEmptyRetiresAfterASync(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	h.provider.EmptyToDeletedFn = func() (appmail.EmptyFolderReport, error) {
		return appmail.EmptyFolderReport{}, appmail.ErrEmptyFolderOutcomeUnknown
	}
	tt := newTester(t, h.renderShell, 1280, 800)
	defer h.view.Close()
	h.waitSynced(t, tt)
	chooseFolderMenuItem(t, tt, "Projects", emptyFolderMenuLabel)
	clickDialogButton(t, tt, emptyFolderConfirmLabel)
	waitMailUntil(t, tt, func() bool { return tt.HasText(emptyFolderUnknown) }, "the unsettled notice")

	if err := tt.Click("Sync"); err != nil {
		t.Fatal(err)
	}
	waitMailUntil(t, tt, func() bool { return h.view.syncStatus == syncUpToDate && !tt.HasText(emptyFolderUnknown) }, "the notice retired by a complete sync")
}

// gatedRename blocks the provider's folder write until release is closed so a
// dialog can be dismissed while the request is in flight.
func gatedFolderWrite(h *mailTestHarness) (release func()) {
	gate := make(chan struct{})
	var once sync.Once
	h.provider.FolderWriteFn = func(_ domainshared.AccountID) (domainmail.FolderReference, error) {
		<-gate
		return h.nestedRef, nil
	}
	return func() { once.Do(func() { close(gate) }) }
}

func TestPendingRenameDialogCanBeClosedAndTheResultStillSurfaces(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	release := gatedFolderWrite(h)
	defer release()
	tt := newTester(t, h.renderShell, 1280, 800)
	defer h.view.Close()
	h.waitSynced(t, tt)

	chooseFolderMenuItem(t, tt, "Alpha", "Rename…")
	h.view.commit(func() { h.view.folderRename.name = "Beta" })
	tt.Frame()
	if err := tt.Click("Rename"); err != nil {
		t.Fatal(err)
	}
	waitMailUntil(t, tt, func() bool { return h.view.folderRename.status == folderMutPending && hasCommand(tt, "Close") }, "a pending dialog that offers Close")
	if hasCommand(tt, "Cancel") {
		t.Fatal("a request in flight cannot be cancelled, so the dialog must not say Cancel")
	}

	tt.Key(0, ui.KeyEscape)
	waitMailUntil(t, tt, func() bool { return !h.view.folderRename.open }, "Escape dismisses the dialog while the request is in flight")

	release()
	waitMailUntil(t, tt, func() bool { return tt.HasText("Folder renamed.") }, "the result surfaces after the dialog was dismissed")
	if got := h.provider.Count("RenameFolder"); got > 1 {
		t.Fatalf("RenameFolder requests = %d, want at most 1", got)
	}
}

func TestPendingMoveDialogCanBeClosedWithTheCloseButton(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	release := gatedFolderWrite(h)
	defer release()
	tt := newTester(t, h.renderShell, 1280, 800)
	defer h.view.Close()
	h.waitSynced(t, tt)

	chooseFolderMenuItem(t, tt, "Alpha", "Move…")
	waitMailUntil(t, tt, func() bool { return h.view.folderMove.status == folderMutReady }, "move candidates")
	if err := tt.Click("Move"); err != nil {
		t.Fatal(err)
	}
	waitMailUntil(t, tt, func() bool { return h.view.folderMove.status == folderMutPending && hasCommand(tt, "Close") }, "a pending dialog that offers Close")

	if err := tt.Click("Close"); err != nil {
		t.Fatal(err)
	}
	waitMailUntil(t, tt, func() bool { return !h.view.folderMove.open }, "Close dismisses the dialog")

	release()
	waitMailUntil(t, tt, func() bool { return tt.HasText("Folder moved.") }, "the result surfaces after the dialog was dismissed")
}

func TestFolderWriteRefusalsAreExplained(t *testing.T) {
	for err, want := range map[error]string{
		appmail.ErrWellKnownFolder:            "Built-in mailbox folders cannot be renamed, moved, or deleted.",
		appmail.ErrDeleteFolderInDeletedItems: "Folders inside Deleted Items cannot be deleted here.",
		appmail.ErrEmptyFolderScope:           "Deleted Items must be emptied with Empty Deleted Items.",
	} {
		if got := mailErrorMessage(err); got != want {
			t.Errorf("mailErrorMessage(%v) = %q, want %q", err, got, want)
		}
	}
	if got := writeRecoveryMessage(recoveryFolderDeleteOutcomeUnknown); got != "The folder may have been deleted. Sync mail before trying again." {
		t.Errorf("delete recovery message = %q", got)
	}
}

// Deleted Items keeps its marker after an empty moved messages into it, so a
// second empty waits for the sync that lists them.
func TestEmptyFolderWaitsForASyncAfterAnEmptyAndIsOfferedAgainAfterIt(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	tt := newTester(t, h.renderShell, 1280, 800)
	defer h.view.Close()
	h.waitSynced(t, tt)
	chooseFolderMenuItem(t, tt, "Projects", emptyFolderMenuLabel)
	clickDialogButton(t, tt, emptyFolderConfirmLabel)
	waitMailUntil(t, tt, func() bool { return tt.HasText("Sync mail to see them in Deleted Items.") }, "the result notice")
	if n := h.view.emptyFolder.notice; n.kind != writeConfirmedNeedsSync || !n.alert {
		t.Fatalf("notice = %+v, want a confirmed result that needs a sync", n)
	}

	openFolderMenu(t, tt, "Alpha")
	if err := chooseMenuItem(tt, emptyFolderMenuLabel); err == nil {
		t.Fatal("a second empty was offered while Deleted Items awaits a sync")
	}
	tt.Key(0, ui.KeyEscape)

	if err := tt.Click("Sync"); err != nil {
		t.Fatal(err)
	}
	waitMailUntil(t, tt, func() bool { return h.view.syncStatus == syncUpToDate && !h.view.emptyFolderNoticeVisible() }, "the sync")
	chooseFolderMenuItem(t, tt, "Alpha", emptyFolderMenuLabel)
}

// emptyFolderChoosable reports whether Empty folder… can be chosen for the
// folder now, and dismisses whatever the attempt opened. A disabled item is
// listed by the menu but cannot be chosen.
func emptyFolderChoosable(t *testing.T, h *mailTestHarness, tt *ui.Tester, folder string) bool {
	t.Helper()
	openFolderMenu(t, tt, folder)
	h.waitFolderOpened(t, tt)
	err := chooseMenuItem(tt, emptyFolderMenuLabel)
	tt.Key(0, ui.KeyEscape)
	if err == nil {
		waitMailUntil(t, tt, func() bool { return !tt.HasText(emptyFolderTitle) }, "the dialog dismissed")
	}
	return err == nil
}

// An empty that moved nothing leaves no marker on either folder, so the user
// can try again at once. One that moved messages keeps Deleted Items marked
// and waits for a sync.
func TestEmptyFolderIsOfferedAgainOnlyWhenTheEmptyLeftNothingToSync(t *testing.T) {
	counts := func(t *testing.T, deleted, failed, uncertain, notTried int) appmail.EmptyFolderCounts {
		t.Helper()
		c, err := appmail.NewEmptyFolderCounts(deleted, failed, uncertain, notTried)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	tests := []struct {
		name        string
		report      func(t *testing.T) appmail.EmptyFolderReport
		wantText    string
		wantOffered bool
	}{
		{"folder already empty", func(*testing.T) appmail.EmptyFolderReport { return appmail.NothingToEmptyReport() },
			"The folder is empty.", true},
		{"server refused every message", func(t *testing.T) appmail.EmptyFolderReport {
			return appmail.EmptyItemsReport(counts(t, 0, 3, 0, 0))
		}, "Nothing moved. The server refused the request. Try again later.", true},
		{"messages moved", func(*testing.T) appmail.EmptyFolderReport { return appmail.FolderEmptiedReport() },
			"Folder emptied.", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := newMailTestHarness(t, allMailCapabilities())
			h.provider.EmptyToDeletedFn = func() (appmail.EmptyFolderReport, error) { return tc.report(t), nil }
			tt := newTester(t, h.renderShell, 1280, 800)
			defer h.view.Close()
			h.waitSynced(t, tt)
			chooseFolderMenuItem(t, tt, "Projects", emptyFolderMenuLabel)
			clickDialogButton(t, tt, emptyFolderConfirmLabel)
			waitMailUntil(t, tt, func() bool { return tt.HasText(tc.wantText) }, "the result notice")

			offered := emptyFolderChoosable(t, h, tt, "Alpha")
			if offered != tc.wantOffered {
				t.Fatalf("Empty folder offered right after the result = %t, want %t", offered, tc.wantOffered)
			}
			if tc.wantOffered {
				return
			}
			if err := tt.Click("Sync"); err != nil {
				t.Fatal(err)
			}
			waitMailUntil(t, tt, func() bool { return h.view.syncStatus == syncUpToDate && !h.view.emptyFolderNoticeVisible() }, "the sync")
			if !emptyFolderChoosable(t, h, tt, "Alpha") {
				t.Fatal("Empty folder is not offered again after the sync")
			}
		})
	}
}

func TestEmptyFolderIsRefusedWhileTheListShowsAnUnreconciledWrite(t *testing.T) {
	for name, tc := range map[string]struct {
		marked   func(h *mailTestHarness) []domainmail.FolderReference
		selected string
	}{
		"the folder itself": {func(h *mailTestHarness) []domainmail.FolderReference {
			return []domainmail.FolderReference{h.nestedRef}
		}, "Alpha"},
		"Deleted Items": {func(h *mailTestHarness) []domainmail.FolderReference {
			return []domainmail.FolderReference{h.deletedRef}
		}, "Deleted Items"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newMailTestHarness(t, allMailCapabilities())
			tt := newTester(t, h.renderShell, 1280, 800)
			defer h.view.Close()
			h.waitSynced(t, tt)
			for _, ref := range tc.marked(h) {
				if err := h.cache.RequireFolderWriteSync(t.Context(), ref); err != nil {
					t.Fatal(err)
				}
			}
			if err := tt.Click(tc.selected); err != nil {
				t.Fatal(err)
			}
			waitMailUntil(t, tt, func() bool { return h.view.folderWriteSyncReq }, "the marker on the selected folder")

			// Options picks its folder, so with Deleted Items on screen the refusal is
			// the gate itself: the menu of Alpha would leave Deleted Items first.
			if tc.selected == "Deleted Items" {
				if h.view.emptyFolderAllowed(h.nestedRef) {
					t.Fatal("Empty folder was allowed with an unreconciled write on Deleted Items")
				}
				return
			}
			openFolderMenu(t, tt, "Alpha")
			if err := chooseMenuItem(tt, emptyFolderMenuLabel); err == nil {
				t.Fatal("Empty folder was offered with an unreconciled write on screen")
			}
		})
	}
}

// A sync that was already running when an empty settled cannot decide it, so
// only a later generation retires the notice.
func TestEmptyFolderNoticeIsRetiredOnlyByALaterSyncGeneration(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	defer h.view.Close()
	h.view.commit(func() { h.view.syncGen = 4 })
	h.view.commit(func() { h.view.emptyFolder.notice = emptyDeletedNotice{kind: writeConfirmedNeedsSync, syncGen: 4} })

	h.view.commit(func() { h.view.retireEmptyFolderNotice(4) })
	if h.view.emptyFolder.notice.kind == writeIdle {
		t.Fatal("a sync of the same generation retired the notice")
	}
	h.view.commit(func() { h.view.emptyFolder.notice.kind = writeFailed })
	h.view.commit(func() { h.view.retireEmptyFolderNotice(5) })
	if h.view.emptyFolder.notice.kind == writeIdle {
		t.Fatal("a failure notice must stay until the user acts again")
	}
	h.view.commit(func() { h.view.emptyFolder.notice.kind = writeConfirmedNeedsSync })
	h.view.commit(func() { h.view.retireEmptyFolderNotice(5) })
	if h.view.emptyFolder.notice.kind != writeIdle {
		t.Fatal("a later sync did not retire the notice")
	}
}
