package calendar

import (
	"testing"

	appaccount "einfach-mail/internal/application/account"
	"einfach-mail/internal/application/applicationtest"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
)

func (h *harness) accountWith(t *testing.T, id string, caps domainaccount.Capabilities) appaccount.ConnectedAccount {
	t.Helper()
	profile, err := domainaccount.NewProfile(applicationtest.AccountID(id), domainaccount.Identity{
		DisplayName: "Synthetic User", MailboxAddress: "user@example.test",
	}, caps)
	if err != nil {
		t.Fatal(err)
	}
	return appaccount.ConnectedAccount{Profile: profile, ProviderKind: h.account.ProviderKind}
}

func TestAnAccountUpdateRunsADeniedSyncAgainAndDropsTheReviewOffer(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		h.provider.Deltas = []applicationtest.CalendarDeltaStep{{Err: appshared.ErrAccessDenied}}
	})
	h.waitFor("failure", func() bool { return h.cal.status == statusFailed })
	if !h.cal.canReviewWritePermission() {
		t.Fatal("the account offers no review to begin with")
	}
	h.provider.Deltas = nil

	h.cal.SetAccount(h.accountWith(t, "calendar",
		domainaccount.NewCapabilities(domainaccount.FullMailCapabilities(), domainaccount.FullCalendarCapabilities())))

	h.waitSynced()
	if h.cal.canReviewWritePermission() {
		t.Error("the view kept the capabilities it had before the review")
	}
	if h.tt.HasText("The calendar server denied calendar access.") {
		t.Errorf("the denied notice is still there; texts=%q", h.tt.Texts())
	}
}

func fullCalendarCaps() domainaccount.Capabilities {
	return domainaccount.NewCapabilities(domainaccount.FullMailCapabilities(), domainaccount.FullCalendarCapabilities())
}

func TestAnAccountUpdateOfAnotherAccountIsNotTaken(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
	h.waitSynced()

	h.cal.SetAccount(h.accountWith(t, "another", fullCalendarCaps()))

	if !h.cal.canReviewWritePermission() {
		t.Error("the view took an account with another identifier")
	}
}

func TestAnAccountUpdateLeavesAGoodViewAlone(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
	h.waitSynced()
	requests := h.cal.requestID

	h.cal.SetAccount(h.accountWith(t, "calendar", fullCalendarCaps()))

	if h.cal.requestID != requests || h.cal.status != statusUpToDate {
		t.Error("an update that fixed nothing loaded the week again")
	}
}

func TestAnAccountUpdateOfAClosedViewIsNotTaken(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
	h.waitSynced()
	h.cal.Close()

	h.cal.SetAccount(h.accountWith(t, "calendar", fullCalendarCaps()))

	if !h.cal.canReviewWritePermission() {
		t.Error("a closed view took the account")
	}
}
