package mail

import (
	"testing"

	"einfach-mail/internal/application/applicationtest"
	domainmail "einfach-mail/internal/domain/mail"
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

	clickCommandBarAction(t, h.tt, "Mark unread")
	waitMailUntil(t, h.tt, func() bool { return state() == domainmail.ReadStateUnread }, "the shown row to turn unread")
	waitMailUntil(t, h.tt, func() bool { return h.tt.HasText("Unread") }, "the Unread badge on the row")

	clickCommandBarAction(t, h.tt, "Mark read")
	waitMailUntil(t, h.tt, func() bool { return state() == domainmail.ReadStateRead }, "the shown row to turn read again")
	waitMailUntil(t, h.tt, func() bool { return !h.tt.HasText("Unread") }, "the Unread badge to go")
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
