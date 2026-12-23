package mail

import (
	"context"
	"strings"
	"testing"

	"einfach-mail/internal/application/applicationtest"
	appmail "einfach-mail/internal/application/mail"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

// newSearchWritesHarness searches "report" in the inbox and opens the Quarterly
// result, so that a write on the open message acts on a row of the search
// results rather than of the folder list.
func newSearchWritesHarness(t *testing.T) *searchUIHarness {
	t.Helper()
	h := newSearchUIHarness(t, searchOptions{debounce: shortDebounce})
	h.typeQuery(t, "report")
	h.waitRows(t, []string{rowQuarterly, rowArchive}, []string{rowLunch})
	if err := h.tt.Click(rowQuarterly); err != nil {
		t.Fatalf("open the search result: %v", err)
	}
	waitMailUntil(t, h.tt, func() bool { return h.view.detail.kind == detailOpened }, "the search result to open")
	return h
}

// shown returns the message the list shows for id, from the list the view
// builds its rows from.
func (h *searchUIHarness) shown(t *testing.T, id string) (domainmail.Message, bool) {
	t.Helper()
	for _, m := range h.view.listMessages() {
		if m.ID() == applicationtest.MessageID(id) {
			return m, true
		}
	}
	return domainmail.Message{}, false
}

func (h *searchUIHarness) wantResultsAfterWrite(t *testing.T, gone string) {
	t.Helper()
	h.waitRows(t, []string{rowArchive}, []string{gone})
	if got := h.fieldValue(t); got != "report" {
		t.Errorf("search field = %q after the write, want the search kept", got)
	}
	if h.hasRow(rowLunch) {
		t.Error("the folder list came back after the write; the search must stay")
	}
}

func TestDeletingASearchResultRemovesItsRow(t *testing.T) {
	h := newSearchWritesHarness(t)
	clickCommandBarAction(t, h.tt, "Delete")
	waitMailUntil(t, h.tt, func() bool { return h.tt.HasText("Moved to Deleted Items.") }, "the delete to finish")
	h.wantResultsAfterWrite(t, rowQuarterly)
}

func TestMovingASearchResultRemovesItsRow(t *testing.T) {
	h := newSearchWritesHarness(t)
	clickCommandBarAction(t, h.tt, "Move to…")
	if err := h.tt.Click("Projects"); err != nil {
		t.Fatalf("choose Projects: %v", err)
	}
	if err := h.tt.Click("Move"); err != nil {
		t.Fatalf("submit Move: %v", err)
	}
	waitMailUntil(t, h.tt, func() bool { return h.tt.HasText("Moved to Projects.") }, "the move to finish")
	h.wantResultsAfterWrite(t, rowQuarterly)
}

func TestJunkingASearchResultRemovesItsRow(t *testing.T) {
	h := newSearchWritesHarness(t)
	clickCommandBarAction(t, h.tt, "Mark as junk")
	waitMailUntil(t, h.tt, func() bool { return h.tt.HasText("Moved to Junk Email.") }, "the junk move to finish")
	h.wantResultsAfterWrite(t, rowQuarterly)
}

func TestReadStateOfASearchResultUpdatesItsRow(t *testing.T) {
	h := newSearchWritesHarness(t)
	state := func() domainmail.ReadState {
		m, ok := h.shown(t, "q1")
		if !ok {
			t.Fatal("the opened result left the search list")
		}
		return m.Metadata().ReadState()
	}
	if state() != domainmail.ReadStateRead {
		t.Fatalf("seed read state = %v, want read", state())
	}

	clickCommandBarAction(t, h.tt, "Mark as unread")
	waitMailUntil(t, h.tt, func() bool { return state() == domainmail.ReadStateUnread }, "the shown row to turn unread")
	rowUnread := func() bool {
		info, ok := h.tt.AccessNamed(rowQuarterly)
		return ok && strings.Contains(info.Description, "Unread")
	}
	waitMailUntil(t, h.tt, rowUnread, "the row to describe itself as unread")

	clickCommandBarAction(t, h.tt, "Mark as read")
	waitMailUntil(t, h.tt, func() bool { return state() == domainmail.ReadStateRead }, "the shown row to turn read again")
	waitMailUntil(t, h.tt, func() bool { return !rowUnread() }, "the row to stop describing itself as unread")
}

func TestFlaggingASearchResultUpdatesItsRow(t *testing.T) {
	h := newSearchWritesHarness(t)
	flag := func() (domainmail.FollowUpFlagStatus, bool) {
		m, ok := h.shown(t, "q1")
		if !ok {
			t.Fatal("the opened result left the search list")
		}
		return m.Metadata().FollowUpFlagStatus().Get()
	}
	clickCommandBarAction(t, h.tt, "Flag")
	waitMailUntil(t, h.tt, func() bool {
		status, ok := flag()
		return ok && status == domainmail.FollowUpFlagged
	}, "the shown row to be flagged")

	clickCommandBarAction(t, h.tt, "Complete flag")
	waitMailUntil(t, h.tt, func() bool {
		status, ok := flag()
		return ok && status == domainmail.FollowUpComplete
	}, "the shown row to be flag complete")
}

// Clearing the search after a write shows the folder list, which must agree
// with the rows the search showed.
func TestFolderListAgreesWithTheSearchAfterAWrite(t *testing.T) {
	h := newSearchWritesHarness(t)
	clickCommandBarAction(t, h.tt, "Delete")
	waitMailUntil(t, h.tt, func() bool { return h.tt.HasText("Moved to Deleted Items.") }, "the delete to finish")
	if err := h.tt.Click("Clear search"); err != nil {
		t.Fatalf("Clear search: %v", err)
	}
	h.waitRows(t, []string{rowArchive, rowLunch}, []string{rowQuarterly})
}

func hitOf(folder domainmail.FolderReference, id string) appmail.SearchHit {
	return serverSearchPage(folder, domainshared.None[appmail.SearchCursor](), id).Hits[0]
}

func hitIDsShown(s *searchState) []string {
	var ids []string
	for _, h := range s.hits {
		ids = append(ids, h.Message.ID().Value())
	}
	return ids
}

// A hit the server list holds is patched and dropped like one the cache holds,
// so the two lists never disagree.
func TestPatchingAndDroppingReachHitsOfTheServerList(t *testing.T) {
	folder := applicationtest.FolderRef(applicationtest.AccountID("search-unit"), "inbox")
	s := &searchState{active: true, shown: true}
	s.server = []appmail.SearchHit{hitOf(folder, "old1"), hitOf(folder, "old2")}
	s.rebuild()

	var unread domainmail.MessageMetadataPatch
	unread.SetReadState(domainmail.ReadStateUnread)
	s.patch(applicationtest.MessageID("old1"), unread)
	for _, h := range s.server {
		wantRead := h.Message.ID() != applicationtest.MessageID("old1")
		if (h.Message.Metadata().ReadState() == domainmail.ReadStateRead) != wantRead {
			t.Errorf("server hit %v read state = %v after the patch", h.Message.ID(), h.Message.Metadata().ReadState())
		}
	}
	for _, m := range s.messages {
		if m.ID() == applicationtest.MessageID("old1") && m.Metadata().ReadState() != domainmail.ReadStateUnread {
			t.Error("the shown row of a server hit missed the patch")
		}
	}

	s.drop(applicationtest.MessageID("old1"))
	if got := strings.Join(hitIDsShown(s), ","); got != "message-old2" {
		t.Fatalf("hits after the drop = %q, want only old2", got)
	}
	if len(s.server) != 1 {
		t.Fatalf("the server list still holds %d hits after the drop", len(s.server))
	}
}

// A page that was in flight when a write dropped a message must not bring the
// message back, and a later search may show it again.
func TestAServerPageDoesNotReAddADroppedMessage(t *testing.T) {
	folder := applicationtest.FolderRef(applicationtest.AccountID("search-unit"), "inbox")
	v := &View{}
	s := &v.search
	s.gen, s.active, s.shown, s.phase = 4, true, true, searchRunningServer
	s.drop(applicationtest.MessageID("old1"))

	page := appmail.SearchPage{Hits: []appmail.SearchHit{hitOf(folder, "old1"), hitOf(folder, "old2")}}
	v.finishServerPage(4, page, nil, false)
	if got := strings.Join(hitIDsShown(s), ","); got != "message-old2" {
		t.Fatalf("hits after the late page = %q, want the dropped message left out", got)
	}
	v.finishServerPage(4, page, nil, true)
	if got := strings.Join(hitIDsShown(s), ","); got != "message-old2" {
		t.Fatalf("hits after a second page = %q, want the dropped message still out", got)
	}

	s.reset()
	s.gen, s.active, s.shown = 5, true, true
	v.finishServerPage(5, page, nil, false)
	if got := strings.Join(hitIDsShown(s), ","); got != "message-old1,message-old2" && got != "message-old2,message-old1" {
		t.Fatalf("hits of a new search = %q, want both again", got)
	}
}

// The race the unit test above models, end to end: the user deletes a result
// while the server page is still in flight.
func TestAWriteWhileTheServerPageIsInFlightKeepsTheMessageOut(t *testing.T) {
	h := newSearchUIHarness(t, searchOptions{debounce: shortDebounce, server: true})
	gate := make(chan struct{})
	h.provider.SearchFn = func(ctx context.Context, folder domainmail.FolderReference, _ domainmail.SearchQuery, _ domainshared.Option[appmail.SearchCursor]) (appmail.SearchPage, error) {
		select {
		case <-gate:
		case <-ctx.Done():
			return appmail.SearchPage{}, ctx.Err()
		}
		return serverSearchPage(folder, domainshared.None[appmail.SearchCursor](), "q1", "old1"), nil
	}
	h.typeQuery(t, "quarterly")
	h.waitRows(t, []string{rowQuarterly}, nil)
	waitMailUntil(t, h.tt, func() bool { return h.tt.HasText(serverRunning) }, "the server run to be in flight")
	if err := h.tt.Click(rowQuarterly); err != nil {
		t.Fatalf("open the result: %v", err)
	}
	waitMailUntil(t, h.tt, func() bool { return h.view.detail.kind == detailOpened }, "the result to open")
	clickCommandBarAction(t, h.tt, "Delete")
	waitMailUntil(t, h.tt, func() bool { return h.tt.HasText("Moved to Deleted Items.") }, "the delete to finish")

	close(gate)
	waitMailUntil(t, h.tt, func() bool { return h.view.search.phase == searchDone }, "the server page to land")
	if _, ok := h.shown(t, "q1"); ok {
		t.Error("the late server page brought the deleted message back")
	}
	if _, ok := h.shown(t, "old1"); !ok {
		t.Error("the late server page lost its other hit")
	}
}
