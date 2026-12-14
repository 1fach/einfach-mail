package calendar_test

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"einfach-mail/internal/application/applicationtest"
	appcalendar "einfach-mail/internal/application/calendar"
	appshared "einfach-mail/internal/application/shared"
	domaincalendar "einfach-mail/internal/domain/calendar"
	"einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

func meetingAttendee(
	t *testing.T,
	address string,
	kind domaincalendar.AttendeeType,
	status domainshared.Option[domaincalendar.ResponseStatus],
) domaincalendar.Attendee {
	t.Helper()
	attendee, err := domaincalendar.NewAttendee(
		applicationtest.Must(mail.ParseRecipient(address)), domainshared.Some("Synthetic Person"), kind, status)
	if err != nil {
		t.Fatal(err)
	}
	return attendee
}

func syntheticOrganizer(t *testing.T) domainshared.Option[domaincalendar.Participant] {
	t.Helper()
	return domainshared.Some(domaincalendar.NewParticipant(
		applicationtest.Must(mail.ParseRecipient("organizer@example.test")), domainshared.Some("Synthetic Organizer")))
}

func notResponded() domainshared.Option[domaincalendar.ResponseStatus] {
	return domainshared.Some(domaincalendar.ResponseNotResponded)
}

// invitationUpsert is a timed event organized by somebody else, with two attendees.
func invitationUpsert(t *testing.T, id string, start time.Time) domaincalendar.DeltaChange {
	t.Helper()
	change := timedUpsert(t, id, "Synthetic invitation", start, start.Add(time.Hour))
	patch, _ := change.Upsert()
	patch.SetIsOrganizer(domainshared.Some(false))
	patch.SetOrganizer(syntheticOrganizer(t))
	patch.SetAttendees([]domaincalendar.Attendee{
		meetingAttendee(t, "ada@example.test", domaincalendar.AttendeeRequired, notResponded()),
		meetingAttendee(t, "room@example.test", domaincalendar.AttendeeResource,
			domainshared.Some(domaincalendar.ResponseAccepted)),
	})
	patch.SetMyResponse(notResponded())
	patch.SetResponseRequested(domainshared.Some(true))
	return domaincalendar.NewUpsertChange(change.ID(), patch)
}

func requireInvitation(t *testing.T, event domaincalendar.Occurrence) {
	t.Helper()
	if !event.IsMeetingInvitation() || !event.CanRespond() || event.IsCancelled() {
		t.Fatalf("event %v is not a respondable invitation", event.ID().Value())
	}
	attendees := event.Attendees()
	if len(attendees) != 2 || attendees[0].Type() != domaincalendar.AttendeeRequired ||
		attendees[1].Type() != domaincalendar.AttendeeResource ||
		attendees[0].Address().Value() != "ada@example.test" {
		t.Fatalf("attendees = %v", attendees)
	}
	if status, _ := attendees[1].Status().Get(); status != domaincalendar.ResponseAccepted {
		t.Fatalf("resource status = %v", status)
	}
	if response, _ := event.MyResponse().Get(); response != domaincalendar.ResponseNotResponded {
		t.Fatalf("my response = %v", response)
	}
	if requested, _ := event.ResponseRequested().Get(); !requested {
		t.Fatal("response requested lost")
	}
	organizer, _ := event.Organizer().Get()
	if organizer.Address().Value() != "organizer@example.test" {
		t.Fatalf("organizer = %v", organizer)
	}
}

func TestMeetingStateSurvivesSyncSparseDeltasAndReopen(t *testing.T) {
	t.Parallel()
	env := newCalendarTestEnv(t)
	ctx := context.Background()
	view := applicationtest.View(env.accountID)
	start := view.Range().Start().Add(9 * time.Hour)

	commitPages(t, env, view, nextPage("1",
		invitationUpsert(t, "invite", start),
		timedUpsert(t, "plain", "Synthetic plain", start.Add(2*time.Hour), start.Add(3*time.Hour)),
	))
	// A sparse delta without the attendees key keeps them and the response; it
	// only flips the cancellation.
	var cancel domaincalendar.OccurrencePatch
	cancel.SetIsCancelled(true)
	commitPages(t, env, view, nextPage("2", domaincalendar.NewUpsertChange(eventIDOf(t, "invite"), cancel)))

	check := func(cache interface {
		ListEvents(context.Context, domaincalendar.ViewReference) ([]domaincalendar.Occurrence, error)
	}, cancelled bool) {
		t.Helper()
		events, err := cache.ListEvents(ctx, view)
		if err != nil {
			t.Fatal(err)
		}
		invite := eventByID(t, events, "invite")
		if invite.IsCancelled() != cancelled || invite.CanRespond() == cancelled {
			t.Fatalf("cancelled = %v, want %v", invite.IsCancelled(), cancelled)
		}
		var uncancelled domaincalendar.OccurrencePatch
		uncancelled.SetIsCancelled(false)
		if err := uncancelled.ApplyTo(&invite); err != nil {
			t.Fatal(err)
		}
		requireInvitation(t, invite)
		plain := eventByID(t, events, "plain")
		if plain.IsMeetingInvitation() || plain.HasAttendees() || plain.IsOrganizer().IsSome() || plain.IsCancelled() {
			t.Fatal("a plain event gained meeting state")
		}
	}
	check(env.cache, true)
	check(env.reopen(t), true)

	// An explicit empty list clears the attendees and None clears the response.
	var clear domaincalendar.OccurrencePatch
	clear.SetAttendees(nil)
	clear.SetMyResponse(domainshared.None[domaincalendar.ResponseStatus]())
	clear.SetIsCancelled(false)
	commitPages(t, env, view, finalPage("3", domaincalendar.NewUpsertChange(eventIDOf(t, "invite"), clear)))
	events, err := env.cache.ListEvents(ctx, view)
	if err != nil {
		t.Fatal(err)
	}
	invite := eventByID(t, events, "invite")
	if invite.HasAttendees() || invite.MyResponse().IsSome() || !invite.CanRespond() {
		t.Fatalf("cleared event = %v attendees, response %v", len(invite.Attendees()), invite.MyResponse())
	}
}

func TestSeriesTemplateMeetingStateReachesItsInstancesButNotExceptions(t *testing.T) {
	t.Parallel()
	env := newCalendarTestEnv(t)
	ctx := context.Background()
	view := applicationtest.View(env.accountID)
	start := view.Range().Start().Add(9 * time.Hour)

	var template domaincalendar.SeriesTemplatePatch
	template.SetSubject(domainshared.Some("Synthetic weekly"))
	template.SetIsAllDay(false)
	template.SetIsOrganizer(domainshared.Some(false))
	template.SetOrganizer(syntheticOrganizer(t))
	template.SetAttendees([]domaincalendar.Attendee{
		meetingAttendee(t, "ada@example.test", domaincalendar.AttendeeRequired, notResponded()),
		meetingAttendee(t, "room@example.test", domaincalendar.AttendeeResource,
			domainshared.Some(domaincalendar.ResponseAccepted)),
	})
	template.SetMyResponse(notResponded())
	template.SetResponseRequested(domainshared.Some(true))
	exception := timedUpsert(t, "exc-1", "Moved", start.Add(48*time.Hour), start.Add(49*time.Hour))
	excPatch, _ := exception.Upsert()
	excPatch.SetSeriesException(eventIDOf(t, "master"))
	excPatch.SetIsOrganizer(domainshared.Some(false))
	commitPages(t, env, view, nextPage("1",
		domaincalendar.NewSeriesMasterChange(eventIDOf(t, "master"), template),
		instanceChange(t, "occ-1", "master", start, start.Add(time.Hour)),
		domaincalendar.NewUpsertChange(exception.ID(), excPatch),
	))
	// The master is cancelled later, which reaches the instance and not the exception.
	var cancel domaincalendar.SeriesTemplatePatch
	cancel.SetIsCancelled(true)
	commitPages(t, env, view, finalPage("2", domaincalendar.NewSeriesMasterChange(eventIDOf(t, "master"), cancel)))

	for _, cache := range []interface {
		ListEvents(context.Context, domaincalendar.ViewReference) ([]domaincalendar.Occurrence, error)
	}{env.cache, env.reopen(t)} {
		events, err := cache.ListEvents(ctx, view)
		if err != nil {
			t.Fatal(err)
		}
		occurrence := eventByID(t, events, "occ-1")
		if !occurrence.IsCancelled() || occurrence.CanRespond() || len(occurrence.Attendees()) != 2 ||
			!occurrence.IsMeetingInvitation() {
			t.Fatal("the instance did not inherit the template's meeting state")
		}
		moved := eventByID(t, events, "exc-1")
		if moved.IsCancelled() || moved.HasAttendees() || !moved.CanRespond() {
			t.Fatal("the template rewrote an exception")
		}
	}
}

func TestReplacementScanPromotesMeetingState(t *testing.T) {
	t.Parallel()
	env := newCalendarTestEnv(t)
	ctx := context.Background()
	view := applicationtest.View(env.accountID)
	start := view.Range().Start().Add(9 * time.Hour)
	commitPages(t, env, view, finalPage("1",
		timedUpsert(t, "invite", "Synthetic invitation", start, start.Add(time.Hour))))
	if _, err := env.cache.BeginCalendarFullResync(ctx, view, domainshared.None[domaincalendar.DeltaLink]()); err != nil {
		t.Fatalf("BeginCalendarFullResync: %v", err)
	}
	commitPages(t, env, view, finalPage("2", invitationUpsert(t, "invite", start)))
	events, err := env.cache.ListEvents(ctx, view)
	if err != nil {
		t.Fatal(err)
	}
	requireInvitation(t, eventByID(t, events, "invite"))
}

func attendeeCreation(
	t *testing.T,
	view domaincalendar.ViewReference,
	attendees ...domaincalendar.Attendee,
) domaincalendar.EventCreation {
	t.Helper()
	draft, err := applicationtest.Creation(view, "Synthetic meeting").Draft().WithAttendees(attendees)
	if err != nil {
		t.Fatal(err)
	}
	return applicationtest.Must(domaincalendar.NewEventCreation(view, draft))
}

func TestPendingCreationKeepsItsAttendeesAcrossReopenAndConfirmsThem(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	ada := meetingAttendee(t, "ada@example.test", domaincalendar.AttendeeRequired,
		domainshared.None[domaincalendar.ResponseStatus]())
	grace := meetingAttendee(t, "grace@example.test", domaincalendar.AttendeeOptional,
		domainshared.None[domaincalendar.ResponseStatus]())

	env := newCalendarTestEnv(t)
	view := applicationtest.View(env.accountID)
	syncViewDelta(t, env, view)
	creation := attendeeCreation(t, view, ada, grace)
	if stage, err := env.cache.StageEventCreation(ctx, creation); err != nil || stage != appcalendar.CreationNewlyStaged {
		t.Fatalf("StageEventCreation = (%v, %v)", stage, err)
	}
	reopened := env.reopen(t)
	pending, found, err := reopened.PendingEventCreation(ctx, env.accountID)
	if err != nil || !found {
		t.Fatalf("PendingEventCreation = (%v, %v)", found, err)
	}
	if !domaincalendar.AttendeesEqualTarget(pending.Creation().Draft().Attendees(), creation.Draft().Attendees()) ||
		len(pending.Creation().Draft().Attendees()) != 2 {
		t.Fatalf("restored attendees = %v", pending.Creation().Draft().Attendees())
	}
	if stage, err := reopened.StageEventCreation(ctx, creation); err != nil || stage != appcalendar.CreationExistingUnresolved {
		t.Fatalf("restaging the same creation = (%v, %v)", stage, err)
	}
	// Another set of attendees is another operation.
	other := applicationtest.Must(domaincalendar.RestoreEventCreation(creation.ID(), view,
		applicationtest.Must(creation.Draft().WithAttendees([]domaincalendar.Attendee{ada}))))
	if _, err := reopened.StageEventCreation(ctx, other); !errors.Is(err, appcalendar.ErrCreationAlreadyPending) {
		t.Errorf("StageEventCreation(other attendees) error = %v, want ErrCreationAlreadyPending", err)
	}

	// The server reorders and enriches attendees; an event without them is not the creation.
	if err := reopened.CommitEventCreation(ctx, creation,
		applicationtest.CreatedOccurrence(attendeeCreation(t, view, ada), "created")); !errors.Is(err, appshared.ErrCacheInvalidData) {
		t.Fatalf("CommitEventCreation(missing attendee) error = %v, want ErrCacheInvalidData", err)
	}
	confirmed := applicationtest.CreatedOccurrence(attendeeCreation(t, view, grace, ada), "created")
	if err := reopened.CommitEventCreation(ctx, creation, confirmed); err != nil {
		t.Fatalf("CommitEventCreation: %v", err)
	}
	events, err := reopened.ListEvents(ctx, view)
	if err != nil || len(eventByID(t, events, confirmed.ID().Value()).Attendees()) != 2 {
		t.Fatalf("stored attendees = %v, %v", events, err)
	}
}

func TestCommitEventUpdateStoresAndChecksAttendees(t *testing.T) {
	t.Parallel()
	env := newCalendarTestEnv(t)
	ctx := context.Background()
	view := applicationtest.View(env.accountID)
	start := view.Range().Start().Add(9 * time.Hour)
	commitPages(t, env, view, finalPage("1", timedUpsert(t, "event-1", "Synthetic event", start, start.Add(time.Hour))))
	cached, err := env.cache.ListEvents(ctx, view)
	if err != nil || len(cached) != 1 {
		t.Fatalf("ListEvents = (%v, %v)", cached, err)
	}
	source := applicationtest.Versioned(cached[0])
	ada := meetingAttendee(t, "ada@example.test", domaincalendar.AttendeeRequired,
		domainshared.None[domaincalendar.ResponseStatus]())
	draft := applicationtest.Must(applicationtest.Must(
		domaincalendar.NewTimedEventUpdateDraft("Synthetic event", start, start.Add(time.Hour))).
		WithAttendees([]domaincalendar.Attendee{ada}))
	update := applicationtest.Must(domaincalendar.NewEventUpdate(source, draft))

	if err := env.cache.CommitEventUpdate(ctx, update, cached[0]); !errors.Is(err, appshared.ErrCacheInvalidData) {
		t.Fatalf("CommitEventUpdate(unchanged attendees) error = %v, want ErrCacheInvalidData", err)
	}
	if err := env.cache.CommitEventUpdate(ctx, update, applicationtest.UpdatedOccurrence(update)); err != nil {
		t.Fatalf("CommitEventUpdate: %v", err)
	}
	events, err := env.cache.ListEvents(ctx, view)
	if err != nil {
		t.Fatal(err)
	}
	if got := eventByID(t, events, "event-1").Attendees(); len(got) != 1 || got[0].Address().Value() != "ada@example.test" {
		t.Fatalf("attendees after update = %v", got)
	}
}

func TestSeriesMasterUpdateRewritesTemplateAttendees(t *testing.T) {
	t.Parallel()
	env := newCalendarTestEnv(t)
	ctx := context.Background()
	view := applicationtest.View(env.accountID)
	start := view.Range().Start().Add(9 * time.Hour)
	var template domaincalendar.SeriesTemplatePatch
	template.SetSubject(domainshared.Some("Synthetic weekly"))
	template.SetIsAllDay(false)
	commitPages(t, env, view, finalPage("1",
		domaincalendar.NewSeriesMasterChange(eventIDOf(t, "master"), template),
		instanceChange(t, "occ-1", "master", start, start.Add(time.Hour)),
	))
	master := applicationtest.SeriesMaster(view, eventIDOf(t, "master"), "Synthetic weekly")
	source := applicationtest.VersionedSeriesMaster(master)
	ada := meetingAttendee(t, "ada@example.test", domaincalendar.AttendeeRequired,
		domainshared.None[domaincalendar.ResponseStatus]())
	draft := applicationtest.Must(applicationtest.Must(
		domaincalendar.NewSeriesMasterTemplateUpdateDraft(master, "Synthetic weekly")).
		WithAttendees([]domaincalendar.Attendee{ada}))
	update := applicationtest.Must(domaincalendar.NewSeriesMasterUpdate(source, draft))
	if err := env.cache.CommitSeriesMasterUpdate(ctx, update, applicationtest.UpdatedSeriesMaster(update)); err != nil {
		t.Fatalf("CommitSeriesMasterUpdate: %v", err)
	}
	events, err := env.cache.ListEvents(ctx, view)
	if err != nil {
		t.Fatal(err)
	}
	if got := eventByID(t, events, "occ-1").Attendees(); len(got) != 1 {
		t.Fatalf("instance attendees = %v", got)
	}
}

func TestCorruptMeetingRowsFailClosed(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for name, statement := range map[string]string{
		"organizer not json":         `UPDATE calendar_events SET organizer_json = 'nope'`,
		"organizer unknown key":      `UPDATE calendar_events SET organizer_json = '{"address":"a@example.test","name":"","extra":1}'`,
		"organizer bad address":      `UPDATE calendar_events SET organizer_json = '{"address":"not an address","name":""}'`,
		"organizer unsanitized name": `UPDATE calendar_events SET organizer_json = '{"address":"a@example.test","name":"  spaced  "}'`,
		"organizer trailing data":    `UPDATE calendar_events SET organizer_json = '{"address":"a@example.test","name":""} {}'`,
		"attendees not json":         `UPDATE calendar_events SET attendees_json = '{'`,
		"attendees empty list":       `UPDATE calendar_events SET attendees_json = '[]'`,
		"attendees unknown type":     `UPDATE calendar_events SET attendees_json = '[{"address":"a@example.test","name":"","type":"chair","status":""}]'`,
		"attendees upper case type":  `UPDATE calendar_events SET attendees_json = '[{"address":"a@example.test","name":"","type":"Required","status":""}]'`,
		"attendees unknown status":   `UPDATE calendar_events SET attendees_json = '[{"address":"a@example.test","name":"","type":"required","status":"maybe"}]'`,
		"attendees duplicate":        `UPDATE calendar_events SET attendees_json = '[{"address":"a@example.test","name":"","type":"required","status":""},{"address":"A@example.test","name":"","type":"optional","status":""}]'`,
		"attendees unsanitized name": `UPDATE calendar_events SET attendees_json = '[{"address":"a@example.test","name":"  spaced  ","type":"required","status":""}]'`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			env := newCalendarTestEnv(t)
			view := applicationtest.View(env.accountID)
			start := view.Range().Start().Add(9 * time.Hour)
			change := invitationUpsert(t, "invite", start)
			commitPages(t, env, view, finalPage("1", change))
			if _, err := env.accountDB.DB().ExecContext(ctx, statement); err != nil {
				t.Fatalf("corrupt row: %v", err)
			}
			if _, err := env.cache.ListEvents(ctx, view); !errors.Is(err, appshared.ErrCacheInvalidData) {
				t.Fatalf("ListEvents error = %v, want ErrCacheInvalidData", err)
			}
		})
	}
	t.Run("series template attendees", func(t *testing.T) {
		t.Parallel()
		env := newCalendarTestEnv(t)
		view := applicationtest.View(env.accountID)
		start := view.Range().Start().Add(9 * time.Hour)
		var template domaincalendar.SeriesTemplatePatch
		template.SetIsAllDay(false)
		commitPages(t, env, view, nextPage("1", domaincalendar.NewSeriesMasterChange(eventIDOf(t, "master"), template)))
		if _, err := env.accountDB.DB().ExecContext(ctx,
			`UPDATE calendar_series_template SET attendees_json = '[]'`); err != nil {
			t.Fatal(err)
		}
		_, err := env.cache.CommitCalendarDeltaPage(ctx, view, finalPage("2",
			instanceChange(t, "occ-1", "master", start, start.Add(time.Hour))), view.Range().Start())
		if !errors.Is(err, appshared.ErrCacheInvalidData) {
			t.Fatalf("CommitCalendarDeltaPage error = %v, want ErrCacheInvalidData", err)
		}
	})
	t.Run("pending creation attendees", func(t *testing.T) {
		t.Parallel()
		env := newCalendarTestEnv(t)
		view := applicationtest.View(env.accountID)
		syncViewDelta(t, env, view)
		ada := meetingAttendee(t, "ada@example.test", domaincalendar.AttendeeRequired,
			domainshared.None[domaincalendar.ResponseStatus]())
		if _, err := env.cache.StageEventCreation(ctx, attendeeCreation(t, view, ada)); err != nil {
			t.Fatal(err)
		}
		if _, err := env.accountDB.DB().ExecContext(ctx,
			`UPDATE calendar_pending_event_creation SET attendees_json = '[{"address":"a@example.test"}]'`); err != nil {
			t.Fatal(err)
		}
		if _, _, err := env.cache.PendingEventCreation(ctx, env.accountID); !errors.Is(err, appshared.ErrCacheInvalidData) {
			t.Fatalf("PendingEventCreation error = %v, want ErrCacheInvalidData", err)
		}
	})
}

func TestMeetingDocumentsRoundTripExactly(t *testing.T) {
	t.Parallel()
	env := newCalendarTestEnv(t)
	ctx := context.Background()
	view := applicationtest.View(env.accountID)
	start := view.Range().Start().Add(9 * time.Hour)
	commitPages(t, env, view, finalPage("1", invitationUpsert(t, "invite", start)))
	var attendees, organizer string
	if err := env.accountDB.DB().QueryRowContext(ctx,
		`SELECT attendees_json, organizer_json FROM calendar_events`).Scan(&attendees, &organizer); err != nil {
		t.Fatal(err)
	}
	if want := `[{"address":"ada@example.test","name":"Synthetic Person","type":"required","status":"notResponded"},` +
		`{"address":"room@example.test","name":"Synthetic Person","type":"resource","status":"accepted"}]`; attendees != want {
		t.Fatalf("attendees_json = %s", attendees)
	}
	if want := `{"address":"organizer@example.test","name":"Synthetic Organizer"}`; organizer != want {
		t.Fatalf("organizer_json = %s", organizer)
	}
	events, err := env.cache.ListEvents(ctx, view)
	if err != nil || !reflect.DeepEqual(
		events[0].Attendees()[0].Address(), applicationtest.Must(mail.ParseRecipient("ada@example.test"))) {
		t.Fatalf("round trip = %v, %v", events, err)
	}
}
