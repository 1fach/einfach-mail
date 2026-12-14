package calendar_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"einfach-mail/internal/application/applicationtest"
	appcalendar "einfach-mail/internal/application/calendar"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domaincalendar "einfach-mail/internal/domain/calendar"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

func (f *calendarFixture) invitation(wholeSeries bool) domaincalendar.VersionedInvitation {
	id := applicationtest.InvitationOccurrence(f.view, "invite").ID()
	return applicationtest.Invitation(f.view, id, wholeSeries)
}

func (f *calendarFixture) answer(t *testing.T, send bool) domaincalendar.MeetingResponseRequest {
	t.Helper()
	return applicationtest.Must(domaincalendar.NewMeetingResponseRequest(
		f.invitation(false), domaincalendar.MeetingResponseAccept, send, domaincalendar.ResponseComment{}))
}

func attendeeDraft(t *testing.T, creation domaincalendar.EventCreation) domaincalendar.EventCreation {
	t.Helper()
	attendee := applicationtest.Must(domaincalendar.NewDraftAttendee(
		applicationtest.Must(domainmail.ParseRecipient("ada@example.test")),
		domainshared.None[string](), domaincalendar.AttendeeRequired))
	draft := applicationtest.Must(creation.Draft().WithAttendees([]domaincalendar.Attendee{attendee}))
	return applicationtest.Must(domaincalendar.NewEventCreation(creation.View(), draft))
}

func TestLoadVersionedInvitationChecksTheEventAndTheProviderAnswer(t *testing.T) {
	t.Parallel()
	t.Run("returns the provider invitation", func(t *testing.T) {
		t.Parallel()
		f := newCalendarFixture(t).synced(t)
		event := applicationtest.InvitationOccurrence(f.view, "invite")
		invitation, err := f.workflow.LoadVersionedInvitation(context.Background(), event, false)
		if err != nil || invitation.EventID() != event.ID() || invitation.IsSeriesMaster() {
			t.Fatalf("LoadVersionedInvitation() = %v, %v", invitation.EventID(), err)
		}
		if f.provider.Count("LoadVersionedInvitation") != 1 || f.cache.Marked(f.view) {
			t.Error("a read marked the view or missed the provider")
		}
	})
	t.Run("an event the user organizes is not respondable", func(t *testing.T) {
		t.Parallel()
		f := newCalendarFixture(t).synced(t)
		_, err := f.workflow.LoadVersionedInvitation(context.Background(), f.event(t), false)
		if !errors.Is(err, appcalendar.ErrEventNotRespondable) || f.provider.Count("LoadVersionedInvitation") != 0 {
			t.Fatalf("LoadVersionedInvitation() error = %v", err)
		}
	})
	t.Run("a cancelled invitation is not respondable", func(t *testing.T) {
		t.Parallel()
		f := newCalendarFixture(t).synced(t)
		event := applicationtest.InvitationOccurrence(f.view, "invite")
		var patch domaincalendar.OccurrencePatch
		patch.SetIsCancelled(true)
		applicationtest.Must(struct{}{}, patch.ApplyTo(&event))
		if _, err := f.workflow.LoadVersionedInvitation(context.Background(), event, false); !errors.Is(err, appcalendar.ErrEventNotRespondable) {
			t.Fatalf("LoadVersionedInvitation() error = %v", err)
		}
	})
	t.Run("a whole-series load needs a recurring event", func(t *testing.T) {
		t.Parallel()
		f := newCalendarFixture(t).synced(t)
		event := applicationtest.InvitationOccurrence(f.view, "invite")
		if _, err := f.workflow.LoadVersionedInvitation(context.Background(), event, true); !errors.Is(err, appcalendar.ErrEventNotRespondable) {
			t.Fatalf("LoadVersionedInvitation() error = %v", err)
		}
	})
	t.Run("a whole-series load asks for the series master", func(t *testing.T) {
		t.Parallel()
		f := newCalendarFixture(t).synced(t)
		masterID := f.master(t).Master().ID()
		event := applicationtest.Must(applicationtest.InvitationOccurrence(f.view, "invite").
			WithSeriesMembership(domaincalendar.OccurrenceSeriesInstance, domainshared.Some(masterID)))
		var asked domainshared.EventID
		var askedMaster bool
		f.provider.LoadInvitationFn = func(view domaincalendar.ViewReference, id domainshared.EventID, master bool) (domaincalendar.VersionedInvitation, error) {
			asked, askedMaster = id, master
			return applicationtest.Invitation(view, id, master), nil
		}
		invitation, err := f.workflow.LoadVersionedInvitation(context.Background(), event, true)
		if err != nil || asked != masterID || !askedMaster || !invitation.IsSeriesMaster() {
			t.Fatalf("LoadVersionedInvitation() = %v, asked %q master %t", err, asked, askedMaster)
		}
	})
	t.Run("an invitation for another event is rejected", func(t *testing.T) {
		t.Parallel()
		f := newCalendarFixture(t).synced(t)
		f.provider.LoadInvitationFn = func(view domaincalendar.ViewReference, _ domainshared.EventID, master bool) (domaincalendar.VersionedInvitation, error) {
			return applicationtest.Invitation(view, applicationtest.Must(domainshared.NewEventID("other")), master), nil
		}
		event := applicationtest.InvitationOccurrence(f.view, "invite")
		if _, err := f.workflow.LoadVersionedInvitation(context.Background(), event, false); !errors.Is(err, appcalendar.ErrInvalidVersionedEvent) {
			t.Fatalf("LoadVersionedInvitation() error = %v", err)
		}
	})
	t.Run("a series master answer to an occurrence load is rejected", func(t *testing.T) {
		t.Parallel()
		f := newCalendarFixture(t).synced(t)
		f.provider.LoadInvitationFn = func(view domaincalendar.ViewReference, id domainshared.EventID, _ bool) (domaincalendar.VersionedInvitation, error) {
			return applicationtest.Invitation(view, id, true), nil
		}
		event := applicationtest.InvitationOccurrence(f.view, "invite")
		if _, err := f.workflow.LoadVersionedInvitation(context.Background(), event, false); !errors.Is(err, appcalendar.ErrInvalidVersionedEvent) {
			t.Fatalf("LoadVersionedInvitation() error = %v", err)
		}
	})
	t.Run("provider error is wrapped", func(t *testing.T) {
		t.Parallel()
		f := newCalendarFixture(t).synced(t)
		f.provider.LoadInvitationFn = func(domaincalendar.ViewReference, domainshared.EventID, bool) (domaincalendar.VersionedInvitation, error) {
			return domaincalendar.VersionedInvitation{}, appcalendar.ErrEventChanged
		}
		event := applicationtest.InvitationOccurrence(f.view, "invite")
		if _, err := f.workflow.LoadVersionedInvitation(context.Background(), event, false); !errors.Is(err, appcalendar.ErrEventChanged) {
			t.Fatalf("LoadVersionedInvitation() error = %v", err)
		}
	})
	t.Run("needs the meeting capability", func(t *testing.T) {
		t.Parallel()
		f := newCalendarFixture(t).synced(t)
		f.provider.Capabilities = domainaccount.TimedCalendarCapabilities()
		event := applicationtest.InvitationOccurrence(f.view, "invite")
		if _, err := f.workflow.LoadVersionedInvitation(context.Background(), event, false); !errors.Is(err, appshared.ErrUnsupportedOperation) {
			t.Fatalf("LoadVersionedInvitation() error = %v", err)
		}
		if f.provider.Count("LoadVersionedInvitation") != 0 {
			t.Fatal("an unsupported load reached the provider")
		}
	})
}

func TestRespondToInvitationMarkerRules(t *testing.T) {
	t.Parallel()
	t.Run("an accepted response keeps the marker and asks for a sync", func(t *testing.T) {
		t.Parallel()
		f := newCalendarFixture(t).synced(t)
		markedAtDispatch := false
		f.provider.RespondFn = func(domaincalendar.MeetingResponseRequest) error {
			markedAtDispatch = f.cache.Marked(f.view)
			return nil
		}
		outcome, err := f.workflow.RespondToInvitation(context.Background(), f.answer(t, true))
		if err != nil || !outcome.NeedsSync {
			t.Fatalf("RespondToInvitation() = %+v, %v", outcome, err)
		}
		if !markedAtDispatch {
			t.Error("the marker was not durable before dispatch")
		}
		if !f.cache.Marked(f.view) {
			t.Error("an accepted response cleared its marker before the sync")
		}
		if f.provider.Count("RespondToInvitation") != 1 {
			t.Errorf("RespondToInvitation calls = %d", f.provider.Count("RespondToInvitation"))
		}
	})
	t.Run("a definite rejection clears the marker", func(t *testing.T) {
		t.Parallel()
		f := newCalendarFixture(t).synced(t)
		f.provider.RespondFn = func(domaincalendar.MeetingResponseRequest) error { return appcalendar.ErrEventResponseRejected }
		_, err := f.workflow.RespondToInvitation(context.Background(), f.answer(t, true))
		if !errors.Is(err, appcalendar.ErrEventResponseRejected) {
			t.Fatalf("RespondToInvitation() error = %v", err)
		}
		if f.cache.Marked(f.view) {
			t.Error("a rejected response kept its marker")
		}
	})
	t.Run("a changed invitation keeps the marker", func(t *testing.T) {
		t.Parallel()
		f := newCalendarFixture(t).synced(t)
		f.provider.RespondFn = func(domaincalendar.MeetingResponseRequest) error { return appcalendar.ErrEventChanged }
		if _, err := f.workflow.RespondToInvitation(context.Background(), f.answer(t, true)); !errors.Is(err, appcalendar.ErrEventChanged) {
			t.Fatalf("RespondToInvitation() error = %v", err)
		}
		if !f.cache.Marked(f.view) {
			t.Error("a changed invitation cleared its marker")
		}
	})
	t.Run("an unknown outcome keeps the marker and is never retried", func(t *testing.T) {
		t.Parallel()
		f := newCalendarFixture(t).synced(t)
		f.provider.RespondFn = func(domaincalendar.MeetingResponseRequest) error { return appcalendar.ErrResponseOutcomeUnknown }
		if _, err := f.workflow.RespondToInvitation(context.Background(), f.answer(t, true)); !errors.Is(err, appcalendar.ErrResponseOutcomeUnknown) {
			t.Fatalf("RespondToInvitation() error = %v", err)
		}
		if !f.cache.Marked(f.view) {
			t.Error("an uncertain response cleared its marker")
		}
		if f.provider.Count("RespondToInvitation") != 1 {
			t.Errorf("RespondToInvitation calls = %d, want 1 (no replay)", f.provider.Count("RespondToInvitation"))
		}
	})
	t.Run("a cancelled call is uncertain", func(t *testing.T) {
		t.Parallel()
		f := newCalendarFixture(t).synced(t)
		f.provider.RespondFn = func(domaincalendar.MeetingResponseRequest) error { return context.Canceled }
		_, err := f.workflow.RespondToInvitation(context.Background(), f.answer(t, true))
		if !errors.Is(err, context.Canceled) || !f.cache.Marked(f.view) {
			t.Fatalf("RespondToInvitation() error = %v, marked %t", err, f.cache.Marked(f.view))
		}
	})
	t.Run("needs the meeting capability", func(t *testing.T) {
		t.Parallel()
		f := newCalendarFixture(t).synced(t)
		f.provider.Capabilities = domainaccount.TimedCalendarCapabilities()
		if _, err := f.workflow.RespondToInvitation(context.Background(), f.answer(t, true)); !errors.Is(err, appshared.ErrUnsupportedOperation) {
			t.Fatalf("RespondToInvitation() error = %v", err)
		}
		if f.provider.Count("RespondToInvitation") != 0 || f.cache.Marked(f.view) {
			t.Fatal("an unsupported response marked the view or reached the provider")
		}
	})
}

func TestWritesWithAttendeesNeedTheMeetingCapability(t *testing.T) {
	t.Parallel()
	timed := func(f *calendarFixture) { f.provider.Capabilities = domainaccount.TimedCalendarCapabilities() }
	t.Run("create", func(t *testing.T) {
		t.Parallel()
		f := newCalendarFixture(t).synced(t)
		timed(f)
		_, err := f.workflow.CreateEvent(context.Background(), attendeeDraft(t, applicationtest.Creation(f.view, "Meeting")))
		if !errors.Is(err, appshared.ErrUnsupportedOperation) {
			t.Fatalf("CreateEvent() error = %v", err)
		}
		if _, found := f.cache.Pending(); found || f.writes() != 0 {
			t.Fatal("an unsupported invite staged a marker or reached the provider")
		}
	})
	t.Run("create without attendees is unaffected", func(t *testing.T) {
		t.Parallel()
		f := newCalendarFixture(t).synced(t)
		timed(f)
		if _, err := f.workflow.CreateEvent(context.Background(), applicationtest.Creation(f.view, "Plain")); err != nil {
			t.Fatalf("CreateEvent() error = %v", err)
		}
	})
	t.Run("delete an event with attendees", func(t *testing.T) {
		t.Parallel()
		f := newCalendarFixture(t).synced(t)
		timed(f)
		withAttendees := applicationtest.InvitationOccurrence(f.view, "meeting")
		var patch domaincalendar.OccurrencePatch
		patch.SetIsOrganizer(domainshared.Some(true))
		applicationtest.Must(struct{}{}, patch.ApplyTo(&withAttendees))
		_, err := f.workflow.DeleteEvent(context.Background(), applicationtest.Versioned(withAttendees))
		if !errors.Is(err, appshared.ErrUnsupportedOperation) || f.writes() != 0 {
			t.Fatalf("DeleteEvent() error = %v, writes = %d", err, f.writes())
		}
	})
	t.Run("update an event with attendees", func(t *testing.T) {
		t.Parallel()
		f := newCalendarFixture(t).synced(t)
		timed(f)
		source := applicationtest.Versioned(applicationtest.InvitationOccurrence(f.view, "meeting"))
		_, err := f.workflow.UpdateEvent(context.Background(), applicationtest.Update(source, "Moved"))
		if !errors.Is(err, appshared.ErrUnsupportedOperation) || f.writes() != 0 {
			t.Fatalf("UpdateEvent() error = %v, writes = %d", err, f.writes())
		}
	})
}

func TestRequiredActionsIncludeTheMeetingActionOnlyForAttendees(t *testing.T) {
	t.Parallel()
	view := newCalendarFixture(t).view
	meeting := domainaccount.CalendarActionWriteMeetingInvites
	creation := applicationtest.Creation(view, "Plain")
	if slices.Contains(appcalendar.RequiredCreateActions(creation), meeting) {
		t.Error("a creation without attendees needs the meeting action")
	}
	if !slices.Contains(appcalendar.RequiredCreateActions(attendeeDraft(t, creation)), meeting) {
		t.Error("a creation with attendees misses the meeting action")
	}
	plain := newCalendarFixture(t).event(t)
	if slices.Contains(appcalendar.RequiredDeleteActions(plain), meeting) {
		t.Error("deleting an event without attendees needs the meeting action")
	}
	invited := applicationtest.InvitationOccurrence(view, "invite")
	if !slices.Contains(appcalendar.RequiredDeleteActions(invited), meeting) {
		t.Error("deleting an event with attendees misses the meeting action")
	}
	if !slices.Contains(appcalendar.RequiredUpdateActions(applicationtest.Update(applicationtest.Versioned(invited), "x")), meeting) {
		t.Error("updating an event with attendees misses the meeting action")
	}
	if slices.Contains(appcalendar.RequiredUpdateActions(applicationtest.Update(applicationtest.Versioned(plain), "x")), meeting) {
		t.Error("updating an event without attendees needs the meeting action")
	}
	master := applicationtest.SeriesMaster(view, applicationtest.Must(domainshared.NewEventID("series")), "Series")
	got := appcalendar.RequiredDeleteSeriesMasterActions(master)
	if slices.Contains(got, meeting) || !slices.Contains(got, domainaccount.CalendarActionWriteRecurringEvents) ||
		!slices.Contains(got, domainaccount.CalendarActionDeleteEvent) {
		t.Errorf("RequiredDeleteSeriesMasterActions(plain) = %v", got)
	}
	attendee := applicationtest.Must(domaincalendar.NewDraftAttendee(
		applicationtest.Must(domainmail.ParseRecipient("ada@example.test")),
		domainshared.None[string](), domaincalendar.AttendeeRequired))
	draft := applicationtest.Must(domaincalendar.NewSeriesMasterTemplateUpdateDraft(master, "Series"))
	draft = applicationtest.Must(draft.WithAttendees([]domaincalendar.Attendee{attendee}))
	invitedMaster := applicationtest.UpdatedSeriesMaster(applicationtest.Must(
		domaincalendar.NewSeriesMasterUpdate(applicationtest.VersionedSeriesMaster(master), draft)))
	if !slices.Contains(appcalendar.RequiredDeleteSeriesMasterActions(invitedMaster), meeting) {
		t.Error("deleting a series with attendees misses the meeting action")
	}
}
