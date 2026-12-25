package calendar

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	appaccount "einfach-mail/internal/application/account"
	"einfach-mail/internal/application/applicationtest"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domaincalendar "einfach-mail/internal/domain/calendar"
	domainshared "einfach-mail/internal/domain/shared"
)

// reviewedName marks the account a review handed to the view. Graph returns the
// same capabilities after a real review, so the name is the only thing that changes.
const reviewedName = "Synthetic Reviewed"

// reviewedAccount is the account of h after a review: the same identifier and the
// same capabilities, review offer included, under another display name.
func (h *harness) reviewedAccount(t *testing.T) appaccount.ConnectedAccount {
	t.Helper()
	return h.accountNamed(t, h.account.Profile.ID(), reviewedName, h.account.Profile.Capabilities())
}

func (h *harness) accountNamed(t *testing.T, id domainshared.AccountID, name string, caps domainaccount.Capabilities) appaccount.ConnectedAccount {
	t.Helper()
	profile, err := domainaccount.NewProfile(id, domainaccount.Identity{
		DisplayName: name, MailboxAddress: "user@example.test",
	}, caps)
	if err != nil {
		t.Fatal(err)
	}
	return appaccount.ConnectedAccount{Profile: profile, ProviderKind: h.account.ProviderKind}
}

func (h *harness) tookTheReview() bool {
	return h.cal.account.Profile.DisplayName() == reviewedName
}

func TestAnAccountUpdateRunsADeniedSyncAgainAndDropsTheDeniedNotice(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		h.provider.Deltas = []applicationtest.CalendarDeltaStep{{Err: appshared.ErrAccessDenied}}
	})
	h.waitFor("failure", func() bool { return h.cal.status == statusFailed })
	h.provider.Deltas = nil

	h.cal.SetAccount(h.reviewedAccount(t))

	h.waitSynced()
	if !h.tookTheReview() {
		t.Error("the view did not take the account")
	}
	if h.tt.HasText("The calendar server denied calendar access.") {
		t.Errorf("the denied notice is still there; texts=%q", h.tt.Texts())
	}
}

func TestAnAccountUpdateOfAnotherAccountIsNotTaken(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
	h.waitSynced()

	h.cal.SetAccount(h.accountNamed(t, applicationtest.AccountID("another"), reviewedName, h.account.Profile.Capabilities()))

	if h.tookTheReview() {
		t.Error("the view took an account with another identifier")
	}
}

func TestAnAccountUpdateLeavesAGoodViewAlone(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
	h.waitSynced()
	requests := h.cal.requestID

	h.cal.SetAccount(h.reviewedAccount(t))

	if h.cal.requestID != requests || h.cal.status != statusUpToDate {
		t.Error("an update that fixed nothing loaded the week again")
	}
}

func TestAnAccountUpdateOfAClosedViewIsNotTaken(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
	h.waitSynced()
	h.cal.Close()

	h.cal.SetAccount(h.reviewedAccount(t))

	if h.tookTheReview() {
		t.Error("a closed view took the account")
	}
}

func TestAReviewReturnsADeniedEditToTheFormWithTheEditsKept(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		h.seedDelta(h.event("e", "Synthetic review", 9*time.Hour))
	})
	h.waitSynced()
	h.waitFor("event", func() bool { return h.tt.HasText("Synthetic review") })
	h.provider.UpdateFn = func(domaincalendar.EventUpdate) (domaincalendar.Occurrence, error) {
		return domaincalendar.Occurrence{}, appshared.ErrAccessDenied
	}
	h.click("Monday, January 7, 09:00 UTC–10:00 UTC, Synthetic review")
	h.click("Edit…")
	h.waitFor("loaded", func() bool { return h.cal.composer != nil && h.cal.composer.phase == phaseEditing })
	h.cal.composer.subject = "Synthetic review (moved)"
	h.click("Save changes")
	h.waitFor("denied", func() bool { return h.cal.composer.phase == phaseUpdateFailed })

	h.cal.SetAccount(h.reviewedAccount(t))
	h.tt.Frame()

	if h.cal.composer.phase != phaseEditing || h.cal.composer.err != nil || h.cal.composer.needsPermissionReview() {
		t.Errorf("phase %v, err %v: the denied notice stayed", h.cal.composer.phase, h.cal.composer.err)
	}
	if h.cal.composer.subject != "Synthetic review (moved)" {
		t.Errorf("subject = %q, the edit was lost", h.cal.composer.subject)
	}
	if _, ok := h.tt.AccessByRole(ui.RoleButton, "Save changes"); !ok {
		t.Errorf("no Save changes button; texts=%q", h.tt.Texts())
	}
}

func TestAReviewAnswersOnlyTheDeniedWritesThatCanBeTriedAgain(t *testing.T) {
	denied := appshared.ErrAccessDenied
	for name, tc := range map[string]struct {
		phase composerPhase
		err   error
		want  composerPhase
	}{
		"update denied":         {phaseUpdateFailed, denied, phaseEditing},
		"delete denied":         {phaseDeleteFailed, denied, phaseEditing},
		"creation denied":       {phaseDraftFailed, denied, phaseDraft},
		"update unavailable":    {phaseUpdateFailed, appshared.ErrServiceUnavailable, phaseUpdateFailed},
		"load denied":           {phaseLoadFailed, denied, phaseLoadFailed},
		"status check denied":   {phaseRecoveryFailed, denied, phaseRecoveryFailed},
		"editing without error": {phaseEditing, nil, phaseEditing},
	} {
		t.Run(name, func(t *testing.T) {
			c := newEditComposer("Edit")
			c.phase, c.err = tc.phase, tc.err

			c.reviewAnswered()

			if c.phase != tc.want {
				t.Errorf("phase = %v, want %v", c.phase, tc.want)
			}
		})
	}
}
