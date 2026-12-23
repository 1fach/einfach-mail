package mail

import (
	"errors"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/application/applicationtest"
	appmail "einfach-mail/internal/application/mail"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/ui/components"
)

func capsWithout(removed domainaccount.MailAction) domainaccount.Capabilities {
	var kept []domainaccount.MailAction
	for action := domainaccount.MailActionSetReadState; action <= domainaccount.MailActionSetInferenceClassification; action++ {
		if action != removed && domainaccount.FullMailCapabilities().Supports(action) {
			kept = append(kept, action)
		}
	}
	return domainaccount.NewCapabilities(domainaccount.NewMailCapabilities(kept...), domainaccount.TimedCalendarCapabilities())
}

func fullCaps() domainaccount.Capabilities {
	return domainaccount.NewCapabilities(domainaccount.FullMailCapabilities(), domainaccount.TimedCalendarCapabilities())
}

// seedAndOpen caches one message in folder, opens that folder and the message.
func (h *mailTestHarness) seedAndOpen(t *testing.T, tt *ui.Tester, folder domainmail.FolderReference, folderName, id string) {
	t.Helper()
	m := makeTestMessage(folder, id, "Alice", "alice@example.test", "Synthetic "+id, "Preview", h.now.Add(-time.Hour),
		domainmail.ReadStateRead, domainshared.None[domainmail.FollowUpFlagStatus]())
	h.cache.SeedMessage(m, domainshared.Some(domainmail.NewMessageBody(domainmail.BodyTypeText, "Body for "+id)))
	h.waitSynced(t, tt)
	if folderName != "Inbox" {
		if err := tt.Click(folderName); err != nil {
			t.Fatalf("open %s: %v", folderName, err)
		}
	}
	row := "Alice <alice@example.test>. Synthetic " + id
	waitMailUntil(t, tt, func() bool { return tt.HasText("Synthetic " + id) }, "message listed")
	if err := tt.Click(row); err != nil {
		t.Fatalf("select message: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return tt.HasText("Body for " + id) }, "message opened")
}

func hasCommand(tt *ui.Tester, label string) bool {
	for _, info := range tt.AccessAll() {
		if info.Name == label && info.Role == ui.RoleButton {
			return true
		}
	}
	return false
}

func TestPermanentDeleteIsOfferedOnlyInDeletedItemsWithTheCapability(t *testing.T) {
	for name, tc := range map[string]struct {
		caps        domainaccount.Capabilities
		folder      string
		wantOffered bool
	}{
		"deleted items with capability":    {fullCaps(), "Deleted Items", true},
		"deleted items without capability": {capsWithout(domainaccount.MailActionPermanentDelete), "Deleted Items", false},
		"inbox with capability":            {fullCaps(), "Inbox", false},
		"archive with capability":          {fullCaps(), "Archive", false},
	} {
		t.Run(name, func(t *testing.T) {
			h := newMailTestHarness(t, tc.caps)
			tt := newTester(t, h.renderShell, 1600, 800)
			defer h.view.Close()
			ref := map[string]domainmail.FolderReference{"Deleted Items": h.deletedRef, "Inbox": h.inboxRef, "Archive": h.archiveRef}[tc.folder]
			h.seedAndOpen(t, tt, ref, tc.folder, "m1")

			offered := hasCommand(tt, permanentDeleteLabel)
			if !offered {
				// A narrow window moves commands into the overflow menu.
				if err := tt.Click("More"); err == nil {
					for _, item := range shownMenu(tt) {
						offered = offered || item == permanentDeleteLabel
					}
					closeMenu(tt)
				}
			}
			if offered != tc.wantOffered {
				t.Fatalf("%q offered = %t, want %t", permanentDeleteLabel, offered, tc.wantOffered)
			}
		})
	}
}

func openConfirmation(t *testing.T, h *mailTestHarness, tt *ui.Tester) {
	t.Helper()
	h.seedAndOpen(t, tt, h.deletedRef, "Deleted Items", "m1")
	clickCommandBarAction(t, tt, permanentDeleteLabel)
	waitMailUntil(t, tt, func() bool { return tt.HasText("This cannot be undone.") }, "confirmation dialog")
}

func TestPermanentDeleteAsksForConfirmationAndDefaultsToCancel(t *testing.T) {
	h := newMailTestHarness(t, fullCaps())
	tt := newTester(t, h.renderShell, 1600, 800)
	defer h.view.Close()
	openConfirmation(t, h, tt)

	if !hasCommand(tt, "Cancel") || !hasCommand(tt, permanentDeleteLabel) {
		t.Fatal("the dialog must offer both Cancel and the destructive button")
	}
	if h.provider.Count("PermanentDeleteMessage") != 0 {
		t.Fatal("opening the dialog sent a request")
	}
	// The default focus is Cancel: Enter dismisses and deletes nothing.
	tt.Key(0, ui.KeyEnter)
	waitMailUntil(t, tt, func() bool { return !tt.HasText("This cannot be undone.") }, "dialog closed")
	if got := h.provider.Count("PermanentDeleteMessage"); got != 0 {
		t.Fatalf("Enter on the default focus sent %d permanent deletes; the destructive button must not hold the focus", got)
	}
	if h.cache.WriteMarker(h.deletedRef) {
		t.Fatal("cancelling committed a recovery marker")
	}
}

func TestPermanentDeleteEscapeCancels(t *testing.T) {
	h := newMailTestHarness(t, fullCaps())
	tt := newTester(t, h.renderShell, 1600, 800)
	defer h.view.Close()
	openConfirmation(t, h, tt)

	tt.Key(0, ui.KeyEscape)
	waitMailUntil(t, tt, func() bool { return !tt.HasText("This cannot be undone.") }, "dialog closed")
	if h.provider.Count("PermanentDeleteMessage") != 0 {
		t.Fatal("Escape sent a permanent delete")
	}
}

func TestPermanentDeleteConfirmedSendsOneRequestAndRemovesTheRow(t *testing.T) {
	h := newMailTestHarness(t, fullCaps())
	tt := newTester(t, h.renderShell, 1600, 800)
	defer h.view.Close()
	openConfirmation(t, h, tt)

	clickDialogButton(t, tt, permanentDeleteLabel)
	waitMailUntil(t, tt, func() bool { return h.provider.Count("PermanentDeleteMessage") == 1 }, "one request")
	waitMailUntil(t, tt, func() bool { return !tt.HasText("Synthetic m1") }, "row removed after confirmation")
	if got := h.provider.Count("PermanentDeleteMessage"); got != 1 {
		t.Fatalf("requests = %d, want 1", got)
	}
}

func TestPermanentDeleteUncertainOutcomeKeepsTheMessageAndSaysSo(t *testing.T) {
	h := newMailTestHarness(t, fullCaps())
	h.provider.PermanentDeleteFn = func() error { return appmail.ErrPermanentDeleteOutcomeUnknown }
	tt := newTester(t, h.renderShell, 1600, 800)
	defer h.view.Close()
	openConfirmation(t, h, tt)

	clickDialogButton(t, tt, permanentDeleteLabel)
	waitMailUntil(t, tt, func() bool { return h.provider.Count("PermanentDeleteMessage") == 1 }, "one request")
	waitMailUntil(t, tt, func() bool { return tt.HasText("may or may not have been deleted") }, "the notice")
	if !tt.HasText("Synthetic m1") {
		t.Fatal("an uncertain delete removed the message from the list")
	}
	if !h.cache.WriteMarker(h.deletedRef) {
		t.Fatal("an uncertain delete cleared the recovery marker")
	}
}

func TestPermanentDeleteDefiniteFailureShowsAnErrorAndKeepsTheMessage(t *testing.T) {
	h := newMailTestHarness(t, fullCaps())
	h.provider.PermanentDeleteFn = func() error { return errors.New("synthetic failure") }
	tt := newTester(t, h.renderShell, 1600, 800)
	defer h.view.Close()
	openConfirmation(t, h, tt)

	clickDialogButton(t, tt, permanentDeleteLabel)
	waitMailUntil(t, tt, func() bool { return h.provider.Count("PermanentDeleteMessage") == 1 }, "one request")
	waitMailUntil(t, tt, func() bool { return tt.HasText("Couldn't delete the message permanently") }, "the error")
	if !tt.HasText("Synthetic m1") || h.cache.WriteMarker(h.deletedRef) {
		t.Fatal("a definite failure must keep the message and clear the marker")
	}
}

// clickDialogButton clicks the rightmost visible button with the label, which
// is the dialog's when the command bar holds a button with the same name.
func clickDialogButton(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	var best *ui.AccessInfo
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleButton && info.Name == label && !info.Offscreen && info.Bounds.W > 0 {
			candidate := info
			if best == nil || candidate.Bounds.Y > best.Bounds.Y {
				best = &candidate
			}
		}
	}
	if best == nil {
		t.Fatalf("no %q button", label)
	}
	tt.ClickAt(ui.Point{X: best.Bounds.X + best.Bounds.W/2, Y: best.Bounds.Y + best.Bounds.H/2})
	tt.Frame()
}

// The sync after an unknown outcome decides it: the server still has the
// message, so it stays listed and the notice says it was not deleted.
func TestPermanentDeleteSyncThatStillListsTheMessageSaysItWasNotDeleted(t *testing.T) {
	h := newMailTestHarness(t, fullCaps())
	h.provider.PermanentDeleteFn = func() error { return appmail.ErrPermanentDeleteOutcomeUnknown }
	tt := newTester(t, h.renderShell, 1600, 800)
	defer h.view.Close()
	openConfirmation(t, h, tt)
	clickDialogButton(t, tt, permanentDeleteLabel)
	waitMailUntil(t, tt, func() bool { return tt.HasText("may or may not have been deleted") }, "the unknown-outcome notice")

	if err := tt.Click("Sync mail"); err != nil {
		t.Fatalf("sync: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return tt.HasText("The message was not deleted") }, "the still-present notice")
	if tt.HasText("may or may not have been deleted") {
		t.Fatal("the unknown-outcome notice survived the sync that decided it")
	}
	if h.provider.Count("PermanentDeleteMessage") != 1 {
		t.Fatal("the sync replayed the delete")
	}
}

// The sync that decides an unknown outcome may finish while the user is in
// another folder. The notice then shows there, and it comes from the cache,
// not from the list on screen.
func TestPermanentDeleteNoticeShowsAfterTheUserLeftDeletedItems(t *testing.T) {
	h := newMailTestHarness(t, fullCaps())
	h.provider.PermanentDeleteFn = func() error { return appmail.ErrPermanentDeleteOutcomeUnknown }
	tt := newTester(t, h.renderShell, 1600, 800)
	defer h.view.Close()
	openConfirmation(t, h, tt)
	clickDialogButton(t, tt, permanentDeleteLabel)
	waitMailUntil(t, tt, func() bool { return tt.HasText("may or may not have been deleted") }, "the unknown-outcome notice")

	if err := tt.Click("Archive"); err != nil {
		t.Fatalf("leave Deleted Items: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return !tt.HasText("Synthetic m1") }, "the Archive list")
	if err := tt.Click("Sync mail"); err != nil {
		t.Fatalf("sync: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return tt.HasText("The message was not deleted") }, "the notice outside Deleted Items")
	if h.provider.Count("PermanentDeleteMessage") != 1 {
		t.Fatal("the sync replayed the delete")
	}
}

func TestPermanentDeleteSyncThatRemovedTheMessageShowsNoNotice(t *testing.T) {
	h := newMailTestHarness(t, fullCaps())
	h.provider.PermanentDeleteFn = func() error { return appmail.ErrPermanentDeleteOutcomeUnknown }
	tt := newTester(t, h.renderShell, 1600, 800)
	defer h.view.Close()
	openConfirmation(t, h, tt)
	clickDialogButton(t, tt, permanentDeleteLabel)
	waitMailUntil(t, tt, func() bool { return tt.HasText("may or may not have been deleted") }, "the unknown-outcome notice")

	h.provider.Deltas = map[domainmail.FolderReference][]applicationtest.DeltaStep{
		h.deletedRef: {{Response: appmail.NewDeltaPageResponse(domainmail.NewDeltaPage(
			[]domainmail.DeltaChange{domainmail.NewRemovedChange(applicationtest.MessageID("m1"))},
			domainmail.CompletedDeltaRound(domainmail.NewDeltaLink("deleted-done"))), 100)}},
	}
	if err := tt.Click("Sync mail"); err != nil {
		t.Fatalf("sync: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return !tt.HasText("may or may not have been deleted") }, "the sync to finish")
	tt.Advance(time.Second)
	if tt.HasText("The message was not deleted") || tt.HasText("Synthetic m1") {
		t.Fatal("a confirmed delete must leave neither the message nor a not-deleted notice")
	}
}

func TestPermanentDeleteCommandDisabledStateFollowsCapabilityFolderAndCache(t *testing.T) {
	h := newMailTestHarness(t, fullCaps())
	tt := newTester(t, h.renderShell, 1600, 800)
	defer h.view.Close()
	h.seedAndOpen(t, tt, h.deletedRef, "Deleted Items", "m1")
	id := applicationtest.MessageID("m1")
	command := func() components.Command {
		t.Helper()
		cmds := h.view.permanentDeleteCommands(id)
		if len(cmds) != 1 {
			t.Fatalf("commands = %d, want 1", len(cmds))
		}
		return cmds[0]
	}

	if command().Disabled {
		t.Fatal("a cached Deleted Items message on a capable account must be enabled")
	}
	if !disabledNotOnDevice([]components.Command{command()})[0].Disabled {
		t.Fatal("a message the cache lacks must be disabled")
	}
	h.view.commit(func() { h.view.folderWriteSyncReq = true })
	if !command().Disabled {
		t.Fatal("a folder that needs a sync must disable the command")
	}
	h.view.commit(func() { h.view.folderWriteSyncReq = false })

	h.view.commit(func() { h.view.selectedFolder = &h.inboxRef })
	if got := h.view.permanentDeleteCommands(id); got != nil {
		t.Fatal("the command must not exist outside Deleted Items")
	}
	h.view.commit(func() { h.view.selectedFolder = &h.deletedRef })

	// The capability case needs its own account: see
	// TestPermanentDeleteIsOfferedOnlyInDeletedItemsWithTheCapability.
	noCap := newMailTestHarness(t, capsWithout(domainaccount.MailActionPermanentDelete))
	defer noCap.view.Close()
	noCap.view.selectedFolder = &noCap.deletedRef
	noCap.view.folders = noCap.provider.Folders
	if got := noCap.view.permanentDeleteCommands(id); got != nil {
		t.Fatal("the command must not exist without the capability")
	}
}
