package mail

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/application/applicationtest"
	appmail "einfach-mail/internal/application/mail"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

// seedExtraDeleted caches n more synthetic messages in Deleted Items before the
// harness syncs and opens the folder.
func (h *mailTestHarness) seedExtraDeleted(n int) {
	for i := range n {
		id := fmt.Sprintf("extra-%d", i)
		h.cache.SeedMessage(
			makeTestMessage(h.deletedRef, id, "Alice", "alice@example.test", "Synthetic "+id, "Preview", h.now.Add(-2*time.Hour),
				domainmail.ReadStateRead, domainshared.None[domainmail.FollowUpFlagStatus]()),
			domainshared.None[domainmail.MessageBody](),
		)
	}
}

func openEmptyConfirmation(t *testing.T, h *mailTestHarness, tt *ui.Tester) {
	t.Helper()
	h.seedAndOpen(t, tt, h.deletedRef, "Deleted Items", "m1")
	chooseFolderMenuItem(t, tt, "Deleted Items", emptyDeletedMenuLabel)
	waitMailUntil(t, tt, func() bool { return tt.HasText("This cannot be undone.") }, "confirmation dialog")
}

func TestEmptyDeletedItemsIsOfferedOnlyInDeletedItemsWithTheCapability(t *testing.T) {
	for name, tc := range map[string]struct {
		caps        domainaccount.Capabilities
		folder      string
		wantOffered bool
	}{
		"deleted items with capability":    {fullCaps(), "Deleted Items", true},
		"deleted items without capability": {capsWithout(domainaccount.MailActionEmptyDeletedItems), "Deleted Items", false},
		"inbox with capability":            {fullCaps(), "Inbox", false},
		"archive with capability":          {fullCaps(), "Archive", false},
	} {
		t.Run(name, func(t *testing.T) {
			h := newMailTestHarness(t, tc.caps)
			tt := newTester(t, h.renderShell, 1600, 800)
			defer h.view.Close()
			ref := map[string]domainmail.FolderReference{"Deleted Items": h.deletedRef, "Inbox": h.inboxRef, "Archive": h.archiveRef}[tc.folder]
			h.seedAndOpen(t, tt, ref, tc.folder, "m1")

			if got := folderMenuOffers(t, tt, tc.folder, emptyDeletedMenuLabel); got != tc.wantOffered {
				t.Fatalf("%q offered = %t, want %t", emptyDeletedMenuLabel, got, tc.wantOffered)
			}
		})
	}
}

// The action belongs to the folder, not to a message: it shows before any
// message is selected.
func TestEmptyDeletedItemsDoesNotNeedASelectedMessage(t *testing.T) {
	h := newMailTestHarness(t, fullCaps())
	tt := newTester(t, h.renderShell, 1600, 800)
	defer h.view.Close()
	h.cache.SeedMessage(
		makeTestMessage(h.deletedRef, "m1", "Alice", "alice@example.test", "Synthetic m1", "Preview", h.now.Add(-time.Hour),
			domainmail.ReadStateRead, domainshared.None[domainmail.FollowUpFlagStatus]()),
		domainshared.None[domainmail.MessageBody](),
	)
	h.waitSynced(t, tt)
	if err := tt.Click("Deleted Items"); err != nil {
		t.Fatal(err)
	}
	waitMailUntil(t, tt, func() bool { return tt.HasText("Synthetic m1") }, "list")
	if !folderMenuOffers(t, tt, "Deleted Items", emptyDeletedMenuLabel) {
		t.Fatal("Empty Deleted Items must be offered without a selected message")
	}
}

func TestEmptyDeletedItemsConfirmationStatesTheStakesAndDefaultsToCancel(t *testing.T) {
	h := newMailTestHarness(t, fullCaps())
	h.seedExtraDeleted(2)
	tt := newTester(t, h.renderShell, 1600, 800)
	defer h.view.Close()
	openEmptyConfirmation(t, h, tt)

	if !hasCommand(tt, "Cancel") || !hasCommand(tt, emptyDeletedConfirmLabel) {
		t.Fatal("the dialog must offer both Cancel and the destructive button")
	}
	for _, want := range []string{
		"This cannot be undone.",
		"Subfolders and their messages are not deleted.",
		"This device lists 3 messages", // the cached count, named as such
		"the server may hold more",     // and said to differ from the server's
	} {
		if !tt.HasText(want) {
			t.Fatalf("the confirmation does not say %q", want)
		}
	}
	if h.provider.Count("EmptyFolder") != 0 {
		t.Fatal("opening the dialog sent a request")
	}
	// The default focus is Cancel: Enter dismisses and deletes nothing.
	tt.Key(0, ui.KeyEnter)
	waitMailUntil(t, tt, func() bool { return !tt.HasText("This cannot be undone.") }, "dialog closed")
	if got := h.provider.Count("EmptyFolder"); got != 0 {
		t.Fatalf("Enter on the default focus sent %d empties; the destructive button must not hold the focus", got)
	}
	if h.cache.WriteMarker(h.deletedRef) {
		t.Fatal("cancelling committed a recovery marker")
	}
}

func TestEmptyDeletedItemsConfirmationOmitsACountItDoesNotKnow(t *testing.T) {
	h := newMailTestHarness(t, fullCaps())
	tt := newTester(t, h.renderShell, 1600, 800)
	defer h.view.Close()
	h.waitSynced(t, tt)
	if err := tt.Click("Deleted Items"); err != nil {
		t.Fatal(err)
	}
	waitMailUntil(t, tt, func() bool { return folderMenuOffers(t, tt, "Deleted Items", emptyDeletedMenuLabel) }, "the command")
	chooseFolderMenuItem(t, tt, "Deleted Items", emptyDeletedMenuLabel)
	waitMailUntil(t, tt, func() bool { return tt.HasText("This cannot be undone.") }, "confirmation dialog")
	if tt.HasText("This device lists") {
		t.Fatal("the dialog invented a count for a folder the cache holds nothing of")
	}
}

func TestEmptyDeletedItemsEscapeCancels(t *testing.T) {
	h := newMailTestHarness(t, fullCaps())
	tt := newTester(t, h.renderShell, 1600, 800)
	defer h.view.Close()
	openEmptyConfirmation(t, h, tt)

	tt.Key(0, ui.KeyEscape)
	waitMailUntil(t, tt, func() bool { return !tt.HasText("This cannot be undone.") }, "dialog closed")
	if h.provider.Count("EmptyFolder") != 0 {
		t.Fatal("Escape sent an empty")
	}
}

func TestEmptyDeletedItemsConfirmedSendsOneRequestAndClearsTheList(t *testing.T) {
	h := newMailTestHarness(t, fullCaps())
	h.seedExtraDeleted(1)
	tt := newTester(t, h.renderShell, 1600, 800)
	defer h.view.Close()
	openEmptyConfirmation(t, h, tt)

	clickDialogButton(t, tt, emptyDeletedConfirmLabel)
	waitMailUntil(t, tt, func() bool { return h.provider.Count("EmptyFolder") == 1 }, "one request")
	waitMailUntil(t, tt, func() bool { return tt.HasText("Deleted Items emptied.") }, "the result notice")
	if tt.HasText("Synthetic m1") || tt.HasText("Synthetic extra-0") {
		t.Fatal("the confirmed empty left messages in the list")
	}
	if h.cache.WriteMarker(h.deletedRef) {
		t.Fatal("a confirmed empty left the folder blocked")
	}
	if got := h.provider.Count("EmptyFolder"); got != 1 {
		t.Fatalf("requests = %d, want 1", got)
	}
}

// Progress is a notice and the window keeps rendering while the request runs.
func TestEmptyDeletedItemsShowsProgressWhileTheRequestRunsAndStaysResponsive(t *testing.T) {
	h := newMailTestHarness(t, fullCaps())
	entered, release := make(chan struct{}), make(chan struct{})
	h.provider.EmptyFolderFn = func() (appmail.EmptyFolderReport, error) {
		close(entered)
		<-release
		return appmail.FolderEmptiedReport(), nil
	}
	tt := newTester(t, h.renderShell, 1600, 800)
	defer h.view.Close()
	openEmptyConfirmation(t, h, tt)
	clickDialogButton(t, tt, emptyDeletedConfirmLabel)
	<-entered

	waitMailUntil(t, tt, func() bool { return tt.HasText("Emptying Deleted Items…") }, "the progress notice while the server works")
	if !h.cache.WriteMarker(h.deletedRef) {
		t.Fatal("the recovery marker must exist for the whole request")
	}
	if !tt.HasText("Synthetic m1") {
		t.Fatal("the list changed before the server confirmed")
	}
	if got := h.provider.Count("EmptyFolder"); got != 1 {
		t.Fatalf("requests = %d during the run, want 1", got)
	}
	close(release)
	waitMailUntil(t, tt, func() bool { return tt.HasText("Deleted Items emptied.") }, "the result notice")
	if tt.HasText("Emptying Deleted Items…") {
		t.Fatal("the progress notice outlived the request")
	}
}

func TestEmptyDeletedItemsUncertainOutcomeKeepsMessagesAndSaysSo(t *testing.T) {
	h := newMailTestHarness(t, fullCaps())
	h.provider.EmptyFolderFn = func() (appmail.EmptyFolderReport, error) {
		return appmail.EmptyFolderReport{}, appmail.ErrEmptyFolderOutcomeUnknown
	}
	tt := newTester(t, h.renderShell, 1600, 800)
	defer h.view.Close()
	openEmptyConfirmation(t, h, tt)

	clickDialogButton(t, tt, emptyDeletedConfirmLabel)
	waitMailUntil(t, tt, func() bool { return h.provider.Count("EmptyFolder") == 1 }, "one request")
	waitMailUntil(t, tt, func() bool { return tt.HasText("may or may not have been emptied") }, "the notice")
	if !tt.HasText("Synthetic m1") {
		t.Fatal("an uncertain empty removed messages from the list")
	}
	if !h.cache.WriteMarker(h.deletedRef) {
		t.Fatal("an uncertain empty cleared the recovery marker")
	}
	// No second dispatch is possible until a sync decides: the command is blocked.
	if info, ok := accessNamed(tt, "Options for Deleted Items"); !ok || !info.Disabled {
		t.Fatal("the Deleted Items menu must stay disabled until a sync decides the first empty")
	}
	tt.Frame()
	if tt.HasText("This cannot be undone.") || h.provider.Count("EmptyFolder") != 1 {
		t.Fatal("the folder accepted another empty before a sync decided the first")
	}
}

func TestEmptyDeletedItemsDefiniteFailureShowsAnErrorAndKeepsMessages(t *testing.T) {
	h := newMailTestHarness(t, fullCaps())
	h.provider.EmptyFolderFn = func() (appmail.EmptyFolderReport, error) {
		return appmail.EmptyFolderReport{}, errors.New("synthetic failure")
	}
	tt := newTester(t, h.renderShell, 1600, 800)
	defer h.view.Close()
	openEmptyConfirmation(t, h, tt)

	clickDialogButton(t, tt, emptyDeletedConfirmLabel)
	waitMailUntil(t, tt, func() bool { return tt.HasText("Couldn't empty Deleted Items") }, "the error")
	if !tt.HasText("Synthetic m1") || h.cache.WriteMarker(h.deletedRef) {
		t.Fatal("a definite failure must keep the messages and clear the marker")
	}
}

func TestEmptyDeletedItemsTooManyMessagesNamesTheLimitAndDeletesNothing(t *testing.T) {
	h := newMailTestHarness(t, fullCaps())
	h.provider.EmptyFolderFn = func() (appmail.EmptyFolderReport, error) {
		return appmail.EmptyFolderReport{}, &appmail.EmptyFolderTooLargeError{Limit: 5000}
	}
	tt := newTester(t, h.renderShell, 1600, 800)
	defer h.view.Close()
	openEmptyConfirmation(t, h, tt)

	clickDialogButton(t, tt, emptyDeletedConfirmLabel)
	waitMailUntil(t, tt, func() bool { return tt.HasText("more than 5000 messages") }, "the refusal")
	if !tt.HasText("Nothing was deleted.") {
		t.Fatal("the refusal must say nothing was deleted")
	}
	if h.cache.WriteMarker(h.deletedRef) || !tt.HasText("Synthetic m1") {
		t.Fatal("a refusal for size must leave the folder untouched and unblocked")
	}
}

func TestEmptyDeletedItemsPartialResultReportsEveryCount(t *testing.T) {
	h := newMailTestHarness(t, fullCaps())
	h.provider.EmptyFolderFn = func() (appmail.EmptyFolderReport, error) {
		counts, err := appmail.NewEmptyFolderCounts(40, 2, 20, 38)
		if err != nil {
			t.Error(err)
		}
		return appmail.EmptyItemsReport(counts), nil
	}
	tt := newTester(t, h.renderShell, 1600, 800)
	defer h.view.Close()
	openEmptyConfirmation(t, h, tt)

	clickDialogButton(t, tt, emptyDeletedConfirmLabel)
	waitMailUntil(t, tt, func() bool { return tt.HasText("Deleted 40 of 100 messages") }, "the tally")
	for _, want := range []string{"2 could not be deleted", "20 may or may not have been deleted", "38 were not tried"} {
		if !tt.HasText(want) {
			t.Fatalf("the tally does not say %q", want)
		}
	}
	if !h.cache.WriteMarker(h.deletedRef) {
		t.Fatal("a partial result must keep the marker until a sync decides each message")
	}
}

// The sync after an unsettled empty decides it and retires the notice.
func TestEmptyDeletedItemsSyncThatRemovedTheMessagesRetiresTheNotice(t *testing.T) {
	h := newMailTestHarness(t, fullCaps())
	h.provider.EmptyFolderFn = func() (appmail.EmptyFolderReport, error) {
		return appmail.EmptyFolderReport{}, appmail.ErrEmptyFolderOutcomeUnknown
	}
	tt := newTester(t, h.renderShell, 1600, 800)
	defer h.view.Close()
	openEmptyConfirmation(t, h, tt)
	clickDialogButton(t, tt, emptyDeletedConfirmLabel)
	waitMailUntil(t, tt, func() bool { return tt.HasText("may or may not have been emptied") }, "the unknown-outcome notice")

	h.provider.Deltas = map[domainmail.FolderReference][]applicationtest.DeltaStep{
		h.deletedRef: {{Response: appmail.NewDeltaPageResponse(domainmail.NewDeltaPage(
			[]domainmail.DeltaChange{domainmail.NewRemovedChange(applicationtest.MessageID("m1"))},
			domainmail.CompletedDeltaRound(domainmail.NewDeltaLink("deleted-done"))), 100)}},
	}
	if err := tt.Click("Sync mail"); err != nil {
		t.Fatalf("sync: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return !tt.HasText("may or may not have been emptied") }, "the sync to settle the notice")
	tt.Advance(time.Second)
	if tt.HasText("Synthetic m1") {
		t.Fatal("the delta removed the message but it is still listed")
	}
	if h.provider.Count("EmptyFolder") != 1 {
		t.Fatal("the sync replayed the empty")
	}
}

func TestEmptyDeletedItemsCommandAvailabilityFollowsCapabilityFolderAndSyncMarker(t *testing.T) {
	h := newMailTestHarness(t, fullCaps())
	tt := newTester(t, h.renderShell, 1600, 800)
	defer h.view.Close()
	h.seedAndOpen(t, tt, h.deletedRef, "Deleted Items", "m1")

	if !h.view.emptyDeletedAvailable() || !h.view.emptyDeletedAllowed() {
		t.Fatal("a synced Deleted Items folder on a capable account must offer an enabled command")
	}
	h.view.commit(func() { h.view.folderWriteSyncReq = true })
	if h.view.emptyDeletedAllowed() || !h.view.emptyDeletedAvailable() {
		t.Fatal("a folder that needs a sync keeps the command visible but disabled")
	}
	h.view.commit(func() { h.view.folderWriteSyncReq = false })

	h.view.commit(func() { h.view.selectedFolder = &h.inboxRef })
	if h.view.emptyDeletedAvailable() {
		t.Fatal("the command must not exist outside Deleted Items")
	}
	h.view.commit(func() { h.view.selectedFolder = &h.deletedRef })

	noCap := newMailTestHarness(t, capsWithout(domainaccount.MailActionEmptyDeletedItems))
	defer noCap.view.Close()
	noCap.view.selectedFolder = &noCap.deletedRef
	noCap.view.folders = noCap.provider.Folders
	if noCap.view.emptyDeletedAvailable() {
		t.Fatal("the command must not exist without the capability")
	}
}
