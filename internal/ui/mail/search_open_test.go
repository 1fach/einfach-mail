package mail

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/application/applicationtest"
	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/ui/components"
)

const (
	syncFirstReason  = "Sync this message first: it is not on this device"
	serverBodyMarker = "Synthetic server body marker"
	oldNotice        = "Server results open in a later version."
)

// newServerHitHarness searches "quarterly" with a provider that finds one
// message the cache lacks (Erin's 2018 report) and holds its text body.
func newServerHitHarness(t *testing.T) *searchUIHarness {
	t.Helper()
	return newServerHitHarnessWidth(t, 0)
}

func newServerHitHarnessWidth(t *testing.T, width int) *searchUIHarness {
	t.Helper()
	h := newSearchUIHarness(t, searchOptions{debounce: shortDebounce, server: true, width: width})
	h.provider.Body = domainmail.NewMessageBody(domainmail.BodyTypeText, serverBodyMarker)
	h.provider.SearchFn = func(_ context.Context, folder domainmail.FolderReference, _ domainmail.SearchQuery, _ domainshared.Option[appmail.SearchCursor]) (appmail.SearchPage, error) {
		return serverSearchPage(folder, domainshared.None[appmail.SearchCursor](), "old1"), nil
	}
	h.typeQuery(t, "quarterly")
	h.waitRows(t, []string{rowQuarterly, rowServerOnly}, nil)
	return h
}

func (h *searchUIHarness) openServerHit(t *testing.T) {
	t.Helper()
	if err := h.tt.Click(rowServerOnly); err != nil {
		t.Fatalf("click the uncached row: %v", err)
	}
	waitMailUntil(t, h.tt, func() bool { return h.view.detail.kind == detailOpened && h.tt.HasText(serverBodyMarker) },
		"the uncached result to open")
}

func TestAnUncachedResultOpensItsServerBody(t *testing.T) {
	h := newServerHitHarness(t)

	if h.tt.HasText(oldNotice) {
		t.Errorf("the row still says %q", oldNotice)
	}
	info, _ := h.tt.AccessNamed(rowServerOnly)
	if strings.Contains(info.Description, oldNotice) || !strings.HasSuffix(info.Description, notOnDeviceLabel) {
		t.Errorf("uncached row describes itself as %q, want it to end with %q and carry no old notice", info.Description, notOnDeviceLabel)
	}

	h.openServerHit(t)
	if h.view.compactPane != compactPaneReader {
		t.Error("opening an uncached result did not show the reader")
	}
	if h.view.detail.opened.LoadedFromCache() {
		t.Error("the uncached result claims its body came from the cache")
	}
	if got := h.provider.Count("FetchMessageBody"); got != 1 {
		t.Errorf("the body was fetched %d times, want once", got)
	}
	for _, call := range h.cache.Calls() {
		if call == "StoreMessageBody" {
			t.Fatal("opening a server result stored its body")
		}
	}
	if _, _, found := h.cache.Entry(h.inboxRef, applicationtest.MessageID("old1")); found {
		t.Fatal("opening a server result created a cache row")
	}
}

func TestAnUncachedResultOpensFromTheKeyboardToo(t *testing.T) {
	h := newServerHitHarness(t)
	rows := h.view.listMessages()
	target := -1
	for i, m := range rows {
		if m.ID() == applicationtest.MessageID("old1") {
			target = i
		}
	}
	if target < 1 {
		t.Fatalf("the uncached hit is at %d in %d rows", target, len(rows))
	}
	h.view.commit(func() { h.view.openMessage(rows[target-1].ID()) })
	waitMailUntil(t, h.tt, func() bool { return h.view.detail.kind == detailOpened }, "the row above to open")
	h.view.commit(func() { h.view.navigateMessageList(components.ListNext) })
	h.tt.Frame()
	waitMailUntil(t, h.tt, func() bool { return h.view.detail.kind == detailOpened && h.tt.HasText(serverBodyMarker) },
		"keyboard navigation to open the uncached result")
}

// Every action is cache-backed, so on an uncached result each one shows
// disabled, with the reason on screen, and none reaches the provider.
func TestAnOpenedUncachedResultDisablesEveryActionWithTheReason(t *testing.T) {
	h := newServerHitHarness(t)
	h.openServerHit(t)

	if !h.tt.HasText(syncFirstReason) {
		t.Fatalf("the reason %q is not on screen; texts=%q", syncFirstReason, h.tt.Texts())
	}
	for _, label := range []string{"Reply", "Reply all", "Forward", "Mark as read", "Flag", "Move to…", "Delete", "Archive", "Mark as junk"} {
		info, ok := readerButton(h.tt, label)
		if !ok {
			t.Errorf("%q is not shown on the uncached result", label)
			continue
		}
		if !info.Disabled {
			t.Errorf("%q is enabled on an uncached result", label)
		}
	}
	// A disabled button ignores a click: try each one anyway.
	for _, label := range []string{"Reply", "Reply all", "Forward", "Mark as read", "Flag", "Move to…", "Delete"} {
		clickIfPresent(h.tt, label)
	}
	for _, call := range h.provider.Calls() {
		switch call {
		case "SetMessageReadState", "SetMessageFollowUpFlagStatus", "MoveMessage", "CopyMessage", "SetJunkStatus",
			"ReplyToMessage", "CreateReplyAllDraft", "CreateForwardDraft", "SendMail", "SendDraft",
			"SetMessageInferenceClassification", "SetSenderInferenceClassificationOverride", "SetMessageCategories":
			t.Errorf("an uncached result reached the provider write %s", call)
		}
	}
	// The handlers refuse too, whatever reaches them.
	h.view.commit(h.view.openReplyComposer)
	h.view.commit(h.view.openReplyAllComposer)
	h.view.commit(h.view.openForwardComposer)
	if h.view.composer != nil && h.view.composer.open {
		t.Error("an uncached result opened a composer")
	}
}

func clickIfPresent(tt *ui.Tester, label string) {
	if info, ok := readerButton(tt, label); ok {
		tt.ClickAt(ui.Point{X: info.Bounds.X + info.Bounds.W/2, Y: info.Bounds.Y + info.Bounds.H/2})
		tt.Frame()
	}
}

// readerButton finds the reader's command button called label. A folder in the
// sidebar can share the name (Archive), so the rightmost button wins: the
// reader sits to the right of the folder list.
func readerButton(tt *ui.Tester, label string) (ui.AccessInfo, bool) {
	var found ui.AccessInfo
	ok := false
	for _, info := range tt.AccessAll() {
		if (info.Role == ui.RoleButton || info.Role == ui.RoleToggleButton) && info.Name == label && !info.Offscreen && (!ok || info.Bounds.X > found.Bounds.X) {
			found, ok = info, true
		}
	}
	return found, ok
}

func TestACachedResultKeepsItsActionsAndShowsNoReason(t *testing.T) {
	h := newServerHitHarness(t)
	if err := h.tt.Click(rowQuarterly); err != nil {
		t.Fatalf("open the cached result: %v", err)
	}
	waitMailUntil(t, h.tt, func() bool { return h.view.detail.kind == detailOpened }, "the cached result to open")
	if h.tt.HasText(syncFirstReason) {
		t.Error("a cached result shows the not-on-device reason")
	}
	if info, ok := h.tt.AccessByRole(ui.RoleButton, "Delete"); !ok || info.Disabled {
		t.Errorf("Delete on a cached result = %+v, ok=%v, want enabled", info, ok)
	}
	if !h.view.detail.opened.LoadedFromCache() && h.provider.Count("FetchMessageBody") == 0 {
		t.Error("a cached result did not open through the cache")
	}
}

func TestAnUncachedResultThatCannotBeFetchedShowsAFailureWithoutTheCause(t *testing.T) {
	h := newServerHitHarness(t)
	h.provider.FetchBodyFn = func(context.Context) (domainmail.MessageBody, error) {
		return domainmail.MessageBody{}, appshared.ErrRateLimited
	}
	if err := h.tt.Click(rowServerOnly); err != nil {
		t.Fatalf("click the uncached row: %v", err)
	}
	waitMailUntil(t, h.tt, func() bool { return h.view.detail.kind == detailFailed }, "the open to fail")
	if !h.tt.HasText(mailErrorMessage(appshared.ErrRateLimited)) {
		t.Errorf("the failure text is missing; texts=%q", h.tt.Texts())
	}
	if !h.hasRow(rowServerOnly) {
		t.Error("the row vanished after a failed open")
	}
}

func TestChangingTheSearchWhileAServerBodyLoadsDropsTheLateBody(t *testing.T) {
	h := newServerHitHarness(t)
	gate := make(chan struct{})
	h.provider.FetchBodyFn = func(context.Context) (domainmail.MessageBody, error) {
		<-gate
		return domainmail.NewMessageBody(domainmail.BodyTypeText, serverBodyMarker), nil
	}
	if err := h.tt.Click(rowServerOnly); err != nil {
		t.Fatalf("click the uncached row: %v", err)
	}
	waitMailUntil(t, h.tt, func() bool { return h.view.detail.kind == detailLoading }, "the body to be loading")
	if err := h.tt.Click("Clear search"); err != nil {
		t.Fatalf("Clear search: %v", err)
	}
	close(gate)
	for range 8 {
		h.tt.Frame()
		time.Sleep(10 * time.Millisecond)
	}
	if h.tt.HasText(serverBodyMarker) {
		t.Error("a body loaded for a search that was cleared is on screen")
	}
}

// The opt-in HTML view is available for an uncached result: it sanitizes the
// body on demand and stores nothing.
func TestAnUncachedResultCanLoadTheSanitizedHTMLView(t *testing.T) {
	h := newServerHitHarness(t)
	renderer := &fakeHTMLRenderer{}
	h.view.opts.HTMLRenderer = renderer
	h.provider.Body = domainmail.NewMessageBody(domainmail.BodyTypeHTML, htmlViewTestBody)
	if err := h.tt.Click(rowServerOnly); err != nil {
		t.Fatalf("click the uncached row: %v", err)
	}
	waitMailUntil(t, h.tt, func() bool { return h.view.detail.kind == detailOpened && h.tt.HasText(textOnlyBlockedNotice) },
		"the uncached HTML result to open text-first")
	if err := h.tt.Click("Load HTML"); err != nil {
		t.Fatalf("Load HTML: %v", err)
	}
	waitMailUntil(t, h.tt, func() bool { return h.tt.HasText(sanitizedHTMLActiveNotice) }, "the HTML view to load")
	docs, _ := renderer.loads()
	if len(docs) != 1 {
		t.Fatalf("LoadHTML calls = %d, want 1", len(docs))
	}
	for _, forbidden := range []string{"tracker.example.test", "evil_script_marker", "<img", "<script"} {
		if strings.Contains(docs[0], forbidden) {
			t.Errorf("loaded document contains %q", forbidden)
		}
	}
	for _, call := range h.cache.Calls() {
		if call == "StoreMessageBody" {
			t.Fatal("the HTML view stored a body")
		}
	}
}

// The list stops at 200 hits, cached and server together: "Show more results"
// follows the provider cursor until then, and the notice asks to refine.
func TestPagingStopsAtTwoHundredResultsAndSaysSo(t *testing.T) {
	h := newSearchUIHarness(t, searchOptions{debounce: shortDebounce, server: true})
	h.provider.SearchFn = func(_ context.Context, folder domainmail.FolderReference, _ domainmail.SearchQuery, c domainshared.Option[appmail.SearchCursor]) (appmail.SearchPage, error) {
		page := 0
		if v, ok := c.Get(); ok {
			page = int(v.Value()[1] - '0')
		}
		ids := make([]string, 0, appmail.SearchPageSize)
		for i := range appmail.SearchPageSize {
			ids = append(ids, fmt.Sprintf("p%d-%03d", page, i))
		}
		next := domainshared.Some(appmail.NewSearchCursor(fmt.Sprintf("p%d", page+1)))
		return serverSearchPage(folder, next, ids...), nil
	}
	h.typeQuery(t, "quarterly")
	for range 6 {
		waitMailUntil(t, h.tt, func() bool {
			return h.view.search.phase == searchDone && !h.view.search.loadingMore
		}, "a search page to land")
		if _, more := h.view.search.next.Get(); !more {
			break
		}
		// The row is far down a 200-row list, outside the window, so the
		// click it stands for is made on the handler it is wired to.
		h.view.commit(h.view.searchMore)
		h.tt.Frame()
	}
	if got := len(h.view.search.hits); got != appmail.MaxSearchHits {
		t.Fatalf("the list holds %d hits, want the cap of %d", got, appmail.MaxSearchHits)
	}
	if _, more := h.view.search.next.Get(); more {
		t.Error("Show more results is still offered at the cap")
	}
	if !h.tt.HasText(searchCappedText) {
		t.Errorf("the refine notice is missing; texts=%q", h.tt.Texts())
	}
	if got := h.provider.Count("SearchMessages"); got != 4 {
		t.Errorf("the provider was asked %d times, want 4 pages of %d", got, appmail.SearchPageSize)
	}
}

// Nothing lists an uncached result once its search is gone, so its reader
// closes with it, while a cached message stays open as before.
func TestClearingTheSearchClosesTheReaderOfAnUncachedResultOnly(t *testing.T) {
	h := newServerHitHarness(t)
	h.openServerHit(t)
	if err := h.tt.Click("Clear search"); err != nil {
		t.Fatalf("Clear search: %v", err)
	}
	if h.view.detail.kind != detailEmpty || h.tt.HasText(serverBodyMarker) {
		t.Errorf("the reader of an uncached result stayed open (detail kind %v)", h.view.detail.kind)
	}

	h.typeQuery(t, "quarterly")
	h.waitRows(t, []string{rowQuarterly}, nil)
	if err := h.tt.Click(rowQuarterly); err != nil {
		t.Fatalf("open the cached result: %v", err)
	}
	waitMailUntil(t, h.tt, func() bool { return h.view.detail.kind == detailOpened }, "the cached result to open")
	if err := h.tt.Click("Clear search"); err != nil {
		t.Fatalf("Clear search: %v", err)
	}
	if h.view.detail.kind != detailOpened {
		t.Errorf("clearing the search closed the reader of a cached message (detail kind %v)", h.view.detail.kind)
	}
}

// On a narrow window the reader's commands fold into a "More" menu. Every
// write in it stays disabled for an uncached result, so the menu cannot be
// used to reach a write the toolbar refuses.
func TestTheOverflowMenuOfAnUncachedResultOffersNoEnabledWrite(t *testing.T) {
	h := newServerHitHarnessWidth(t, 1000)
	h.openServerHit(t)
	if err := h.tt.Click("More"); err != nil {
		t.Fatalf("open the overflow menu: %v", err)
	}
	writes := []string{
		"Reply", "Reply all", "Forward", "Mark as read", "Mark as unread", "Flag", "Clear flag",
		"Move to…", "Copy to…", "Archive", "Delete", "Mark as junk", "Not junk",
	}
	disabled := map[string]bool{}
	for _, label := range writes {
		err := chooseMenuItem(h.tt, label)
		switch {
		case err == nil:
			t.Errorf("the overflow item %q was chosen on an uncached result", label)
			return // the menu closed on a successful choice
		case strings.Contains(err.Error(), "is disabled"):
			disabled[label] = true
		case strings.Contains(err.Error(), "has no item"):
		default:
			t.Errorf("choosing %q: unexpected error %v", label, err)
		}
	}
	for _, label := range []string{"Copy to…"} {
		if !disabled[label] {
			t.Errorf("%q is not shown disabled in the overflow menu", label)
		}
	}
	for _, call := range h.provider.Calls() {
		switch call {
		case "SetMessageReadState", "SetMessageFollowUpFlagStatus", "MoveMessage", "CopyMessage", "SetJunkStatus",
			"DeleteMessage", "ReplyToMessage", "CreateReplyAllDraft", "CreateForwardDraft",
			"SetMessageInferenceClassification", "SetSenderInferenceClassificationOverride", "SetMessageCategories":
			t.Errorf("the overflow menu reached the provider write %s", call)
		}
	}
}

// The disabled buttons are not the only guard: a handler that reaches an
// uncached result starts nothing and opens no dialog.
func TestWriteHandlersRefuseAnUncachedResult(t *testing.T) {
	h := newServerHitHarness(t)
	h.openServerHit(t)
	v := h.view

	v.toggleSelectedReadState()
	v.updateSelectedFollowUpFlag(domainmail.FollowUpFlagged)
	v.updateSelectedJunkStatus(domainmail.JunkStatusJunk)
	v.startWellKnownMove(domainmail.FolderKindArchive)
	v.startWellKnownMove(domainmail.FolderKindDeletedItems)
	v.openMessagePicker(false)
	v.updateSelectedInferenceClassification(domainmail.InferenceClassificationOther, false)
	v.updateSelectedInferenceClassification(domainmail.InferenceClassificationOther, true)
	if v.messageUpdateActive {
		t.Error("a write handler started an update on an uncached result")
	}
	if v.messagePicker.open {
		t.Error("the move picker opened for an uncached result")
	}
	v.openMessagePicker(true)
	if v.messagePicker.open {
		t.Error("the copy picker opened for an uncached result")
	}
	for _, call := range h.provider.Calls() {
		switch call {
		case "SetMessageReadState", "SetMessageFollowUpFlagStatus", "MoveMessage", "CopyMessage", "SetJunkStatus":
			t.Errorf("a handler reached the provider write %s", call)
		}
	}
}
