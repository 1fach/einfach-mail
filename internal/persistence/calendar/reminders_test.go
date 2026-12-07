package calendar_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"einfach-mail/internal/application/applicationtest"
	appcalendar "einfach-mail/internal/application/calendar"
	appshared "einfach-mail/internal/application/shared"
	domaincalendar "einfach-mail/internal/domain/calendar"
	domainshared "einfach-mail/internal/domain/shared"
)

func reminderMinutes(t *testing.T, minutes int) domaincalendar.Reminder {
	t.Helper()
	return applicationtest.Must(domaincalendar.NewReminder(minutes))
}

func teamsProvider() domainshared.Option[domaincalendar.OnlineMeetingProvider] {
	return domainshared.Some(domaincalendar.OnlineMeetingProviderTeamsForBusiness)
}

// detailedUpsert is a timed event with a reminder and a Teams meeting.
func detailedUpsert(t *testing.T, id string, minutes int, start time.Time) domaincalendar.DeltaChange {
	t.Helper()
	change := timedUpsert(t, id, "Synthetic detailed", start, start.Add(time.Hour))
	patch, _ := change.Upsert()
	patch.SetReminder(domainshared.Some(reminderMinutes(t, minutes)))
	patch.SetOnlineMeeting(true)
	patch.SetOnlineMeetingProvider(teamsProvider())
	return domaincalendar.NewUpsertChange(change.ID(), patch)
}

func eventByID(t *testing.T, events []domaincalendar.Occurrence, id string) domaincalendar.Occurrence {
	t.Helper()
	for _, event := range events {
		if event.ID().Value() == id {
			return event
		}
	}
	t.Fatalf("event %q not found among %d events", id, len(events))
	return domaincalendar.Occurrence{}
}

func requireDetails(
	t *testing.T,
	event domaincalendar.Occurrence,
	minutes int,
	online bool,
) {
	t.Helper()
	wantReminder := domainshared.None[domaincalendar.Reminder]()
	if minutes >= 0 {
		wantReminder = domainshared.Some(reminderMinutes(t, minutes))
	}
	if event.Reminder() != wantReminder || event.IsOnlineMeeting() != online ||
		(online && event.OnlineMeetingProvider() != teamsProvider()) ||
		(!online && event.OnlineMeetingProvider().IsSome()) {
		t.Fatalf("event details = (%v, %v, %v), want reminder minutes %d and online %v",
			event.Reminder(), event.IsOnlineMeeting(), event.OnlineMeetingProvider(), minutes, online)
	}
}

func TestEventReminderAndOnlineMeetingSurviveSyncAndReopen(t *testing.T) {
	t.Parallel()
	env := newCalendarTestEnv(t)
	ctx := context.Background()
	view := applicationtest.View(env.accountID)
	start := view.Range().Start().Add(9 * time.Hour)

	commitPages(t, env, view, nextPage("1",
		detailedUpsert(t, "detailed", 15, start),
		timedUpsert(t, "plain", "Synthetic plain", start.Add(2*time.Hour), start.Add(3*time.Hour)),
	))
	// A sparse delta moves only the lead time of an event that has a reminder, and
	// leaves an event without a reminder alone.
	var minutesOnly domaincalendar.OccurrencePatch
	minutesOnly.SetReminderMinutesIfOn(reminderMinutes(t, 60))
	commitPages(t, env, view, finalPage("2",
		domaincalendar.NewUpsertChange(eventIDOf(t, "detailed"), minutesOnly),
		domaincalendar.NewUpsertChange(eventIDOf(t, "plain"), minutesOnly),
	))

	check := func(cache interface {
		ListEvents(context.Context, domaincalendar.ViewReference) ([]domaincalendar.Occurrence, error)
	}) {
		t.Helper()
		events, err := cache.ListEvents(ctx, view)
		if err != nil {
			t.Fatalf("ListEvents: %v", err)
		}
		requireDetails(t, eventByID(t, events, "detailed"), 60, true)
		requireDetails(t, eventByID(t, events, "plain"), -1, false)
	}
	check(env.cache)
	check(env.reopen(t))
}

func TestSparseDeltaClearsReminderAndOnlineMeeting(t *testing.T) {
	t.Parallel()
	env := newCalendarTestEnv(t)
	view := applicationtest.View(env.accountID)
	start := view.Range().Start().Add(9 * time.Hour)
	commitPages(t, env, view, nextPage("1", detailedUpsert(t, "detailed", 15, start)))

	var clear domaincalendar.OccurrencePatch
	clear.SetReminder(domainshared.None[domaincalendar.Reminder]())
	clear.SetOnlineMeeting(false)
	commitPages(t, env, view, finalPage("2", domaincalendar.NewUpsertChange(eventIDOf(t, "detailed"), clear)))

	events, err := env.cache.ListEvents(context.Background(), view)
	if err != nil {
		t.Fatal(err)
	}
	requireDetails(t, eventByID(t, events, "detailed"), -1, false)
}

func TestReplacementScanPromotesRemindersAndMeetings(t *testing.T) {
	t.Parallel()
	env := newCalendarTestEnv(t)
	ctx := context.Background()
	view := applicationtest.View(env.accountID)
	start := view.Range().Start().Add(9 * time.Hour)
	commitPages(t, env, view, finalPage("1",
		timedUpsert(t, "detailed", "Synthetic detailed", start, start.Add(time.Hour))))

	if _, err := env.cache.BeginCalendarFullResync(ctx, view, domainshared.None[domaincalendar.DeltaLink]()); err != nil {
		t.Fatalf("BeginCalendarFullResync: %v", err)
	}
	// The visible snapshot keeps the old values until the scan completes.
	events, err := env.cache.ListEvents(ctx, view)
	if err != nil {
		t.Fatal(err)
	}
	requireDetails(t, eventByID(t, events, "detailed"), -1, false)

	commitPages(t, env, view, finalPage("2", detailedUpsert(t, "detailed", 30, start)))
	events, err = env.cache.ListEvents(ctx, view)
	if err != nil {
		t.Fatal(err)
	}
	requireDetails(t, eventByID(t, events, "detailed"), 30, true)
}

func TestSeriesTemplateReminderAndMeetingReachItsInstances(t *testing.T) {
	t.Parallel()
	env := newCalendarTestEnv(t)
	ctx := context.Background()
	view := applicationtest.View(env.accountID)
	start := view.Range().Start().Add(9 * time.Hour)

	var template domaincalendar.SeriesTemplatePatch
	template.SetSubject(domainshared.Some("Synthetic weekly"))
	template.SetIsAllDay(false)
	template.SetReminder(domainshared.Some(reminderMinutes(t, 10)))
	template.SetOnlineMeeting(true)
	template.SetOnlineMeetingProvider(teamsProvider())
	commitPages(t, env, view, nextPage("1",
		domaincalendar.NewSeriesMasterChange(eventIDOf(t, "master"), template),
		instanceChange(t, "occ-1", "master", start, start.Add(time.Hour)),
	))
	// The master's later sparse update turns the meeting off for every instance.
	var off domaincalendar.SeriesTemplatePatch
	off.SetOnlineMeeting(false)
	off.SetReminderMinutesIfOn(reminderMinutes(t, 20))
	commitPages(t, env, view, finalPage("2",
		domaincalendar.NewSeriesMasterChange(eventIDOf(t, "master"), off),
		instanceChange(t, "occ-2", "master", start.Add(24*time.Hour), start.Add(25*time.Hour)),
	))

	for _, cache := range []interface {
		ListEvents(context.Context, domaincalendar.ViewReference) ([]domaincalendar.Occurrence, error)
	}{env.cache, env.reopen(t)} {
		events, err := cache.ListEvents(ctx, view)
		if err != nil {
			t.Fatal(err)
		}
		requireDetails(t, eventByID(t, events, "occ-1"), 20, false)
		requireDetails(t, eventByID(t, events, "occ-2"), 20, false)
	}
}

func detailedCreation(t *testing.T, env *calendarTestEnv, view domaincalendar.ViewReference) domaincalendar.EventCreation {
	t.Helper()
	meeting := applicationtest.Must(domaincalendar.EnableOnlineMeeting(domaincalendar.OnlineMeetingProviderTeamsForBusiness))
	draft := applicationtest.Creation(view, "Synthetic detailed").Draft().
		WithReminder(domaincalendar.SetReminder(reminderMinutes(t, 15))).
		WithOnlineMeeting(meeting)
	return applicationtest.Must(domaincalendar.NewEventCreation(view, draft))
}

func TestPendingCreationKeepsItsReminderAndOnlineMeetingAcrossReopen(t *testing.T) {
	t.Parallel()
	env := newCalendarTestEnv(t)
	ctx := context.Background()
	view := applicationtest.View(env.accountID)
	syncViewDelta(t, env, view)
	creation := detailedCreation(t, env, view)
	if stage, err := env.cache.StageEventCreation(ctx, creation); err != nil || stage != appcalendar.CreationNewlyStaged {
		t.Fatalf("StageEventCreation = (%v, %v)", stage, err)
	}
	reopened := env.reopen(t)
	pending, found, err := reopened.PendingEventCreation(ctx, env.accountID)
	if err != nil || !found {
		t.Fatalf("PendingEventCreation = (%v, %v)", found, err)
	}
	draft := pending.Creation().Draft()
	if draft.Reminder() != creation.Draft().Reminder() || draft.OnlineMeeting() != creation.Draft().OnlineMeeting() {
		t.Fatalf("restored reminder %v and meeting %v lost the request", draft.Reminder(), draft.OnlineMeeting())
	}
	if stage, err := reopened.StageEventCreation(ctx, creation); err != nil || stage != appcalendar.CreationExistingUnresolved {
		t.Fatalf("restaging the same creation = (%v, %v)", stage, err)
	}

	// A creation that differs only in its reminder or meeting is another operation.
	restore := func(draft domaincalendar.EventDraft) domaincalendar.EventCreation {
		return applicationtest.Must(domaincalendar.RestoreEventCreation(creation.ID(), view, draft))
	}
	for name, other := range map[string]domaincalendar.EventCreation{
		"other reminder": restore(creation.Draft().WithReminder(domaincalendar.SetReminder(reminderMinutes(t, 30)))),
		"no reminder":    restore(creation.Draft().WithReminder(domaincalendar.ReminderSetting{})),
		"meeting off":    restore(creation.Draft().WithOnlineMeeting(domaincalendar.DisableOnlineMeeting())),
		"no meeting":     restore(creation.Draft().WithOnlineMeeting(domaincalendar.OnlineMeetingSetting{})),
	} {
		if _, err := reopened.StageEventCreation(ctx, other); !errors.Is(err, appcalendar.ErrCreationAlreadyPending) {
			t.Errorf("%s: StageEventCreation error = %v, want ErrCreationAlreadyPending", name, err)
		}
	}
}

func TestPendingCreationRoundTripsEveryReminderAndMeetingMode(t *testing.T) {
	t.Parallel()
	meeting := applicationtest.Must(domaincalendar.EnableOnlineMeeting(domaincalendar.OnlineMeetingProviderSkypeForBusiness))
	for name, apply := range map[string]func(domaincalendar.EventDraft) domaincalendar.EventDraft{
		"unspecified": func(d domaincalendar.EventDraft) domaincalendar.EventDraft { return d },
		"reminder off": func(d domaincalendar.EventDraft) domaincalendar.EventDraft {
			return d.WithReminder(domaincalendar.ClearReminder())
		},
		"reminder at time of event": func(d domaincalendar.EventDraft) domaincalendar.EventDraft {
			return d.WithReminder(domaincalendar.SetReminder(reminderMinutes(t, 0)))
		},
		"maximum reminder": func(d domaincalendar.EventDraft) domaincalendar.EventDraft {
			return d.WithReminder(domaincalendar.SetReminder(reminderMinutes(t, domaincalendar.MaxReminderMinutes)))
		},
		"meeting off": func(d domaincalendar.EventDraft) domaincalendar.EventDraft {
			return d.WithOnlineMeeting(domaincalendar.DisableOnlineMeeting())
		},
		"skype meeting": func(d domaincalendar.EventDraft) domaincalendar.EventDraft { return d.WithOnlineMeeting(meeting) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			env := newCalendarTestEnv(t)
			ctx := context.Background()
			view := applicationtest.View(env.accountID)
			syncViewDelta(t, env, view)
			draft := apply(applicationtest.Creation(view, "Synthetic").Draft())
			creation := applicationtest.Must(domaincalendar.NewEventCreation(view, draft))
			if _, err := env.cache.StageEventCreation(ctx, creation); err != nil {
				t.Fatal(err)
			}
			pending, found, err := env.reopen(t).PendingEventCreation(ctx, env.accountID)
			if err != nil || !found {
				t.Fatalf("PendingEventCreation = (%v, %v)", found, err)
			}
			if got := pending.Creation().Draft(); got.Reminder() != draft.Reminder() || got.OnlineMeeting() != draft.OnlineMeeting() {
				t.Fatalf("restored (%v, %v), want (%v, %v)", got.Reminder(), got.OnlineMeeting(), draft.Reminder(), draft.OnlineMeeting())
			}
		})
	}
}

func TestCommitEventCreationChecksReminderAndAcceptsADeclinedMeeting(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	stage := func(t *testing.T) (*calendarTestEnv, domaincalendar.ViewReference, domaincalendar.EventCreation) {
		t.Helper()
		env := newCalendarTestEnv(t)
		view := applicationtest.View(env.accountID)
		syncViewDelta(t, env, view)
		creation := detailedCreation(t, env, view)
		if _, err := env.cache.StageEventCreation(ctx, creation); err != nil {
			t.Fatal(err)
		}
		return env, view, creation
	}

	env, view, creation := stage(t)
	confirmed := applicationtest.CreatedOccurrence(creation, "created")
	if err := env.cache.CommitEventCreation(ctx, creation, confirmed); err != nil {
		t.Fatalf("CommitEventCreation: %v", err)
	}
	events, err := env.cache.ListEvents(ctx, view)
	if err != nil {
		t.Fatal(err)
	}
	requireDetails(t, eventByID(t, events, confirmed.ID().Value()), 15, true)

	env, view, creation = stage(t)
	declined := applicationtest.WithoutOnlineMeeting(applicationtest.CreatedOccurrence(creation, "created"))
	if err := env.cache.CommitEventCreation(ctx, creation, declined); err != nil {
		t.Fatalf("CommitEventCreation(declined meeting): %v", err)
	}
	events, err = env.cache.ListEvents(ctx, view)
	if err != nil {
		t.Fatal(err)
	}
	requireDetails(t, eventByID(t, events, declined.ID().Value()), 15, false)
	if _, found, err := env.cache.PendingEventCreation(ctx, env.accountID); err != nil || found {
		t.Fatalf("marker after a declined meeting = (%v, %v), want cleared", found, err)
	}

	env, _, creation = stage(t)
	wrongReminder := applicationtest.Must(domaincalendar.NewEventCreation(
		creation.View(), creation.Draft().WithReminder(domaincalendar.SetReminder(reminderMinutes(t, 5)))))
	if err := env.cache.CommitEventCreation(ctx, creation, applicationtest.CreatedOccurrence(wrongReminder, "created")); !errors.Is(err, appshared.ErrCacheInvalidData) {
		t.Fatalf("CommitEventCreation(other reminder) error = %v, want ErrCacheInvalidData", err)
	}
}

func TestCommitEventUpdateStoresReminderAndMeetingInEveryCachedView(t *testing.T) {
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
	meeting := applicationtest.Must(domaincalendar.EnableOnlineMeeting(domaincalendar.OnlineMeetingProviderTeamsForBusiness))
	draft := applicationtest.Must(domaincalendar.NewTimedEventUpdateDraft("Synthetic event", start, start.Add(time.Hour))).
		WithReminder(domaincalendar.SetReminder(reminderMinutes(t, 45))).
		WithOnlineMeeting(meeting)
	update := applicationtest.Must(domaincalendar.NewEventUpdate(source, draft))

	if err := env.cache.CommitEventUpdate(ctx, update, applicationtest.UpdatedOccurrence(update)); err != nil {
		t.Fatalf("CommitEventUpdate: %v", err)
	}
	events, err := env.cache.ListEvents(ctx, view)
	if err != nil {
		t.Fatal(err)
	}
	requireDetails(t, eventByID(t, events, "event-1"), 45, true)

	// A server that declined the meeting still commits the rest of the update.
	declined := applicationtest.WithoutOnlineMeeting(applicationtest.UpdatedOccurrence(update))
	if err := env.cache.CommitEventUpdate(ctx, update, declined); err != nil {
		t.Fatalf("CommitEventUpdate(declined meeting): %v", err)
	}
	events, _ = env.cache.ListEvents(ctx, view)
	requireDetails(t, eventByID(t, events, "event-1"), 45, false)

	// An event without the requested reminder is not the confirmed update.
	other := applicationtest.Must(domaincalendar.NewEventUpdate(source, draft.WithReminder(domaincalendar.SetReminder(reminderMinutes(t, 5)))))
	if err := env.cache.CommitEventUpdate(ctx, other, applicationtest.UpdatedOccurrence(update)); !errors.Is(err, appshared.ErrCacheInvalidData) {
		t.Fatalf("CommitEventUpdate(other reminder) error = %v, want ErrCacheInvalidData", err)
	}
}

func TestCorruptReminderAndMeetingRowsFailClosed(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for name, statement := range map[string]string{
		"lead time above the maximum": `UPDATE calendar_events SET reminder_minutes = 2147483648`,
		"provider without a meeting":  `UPDATE calendar_events SET is_online_meeting = 0, online_meeting_provider = 'teamsForBusiness'`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			env := newCalendarTestEnv(t)
			view := applicationtest.View(env.accountID)
			start := view.Range().Start().Add(9 * time.Hour)
			commitPages(t, env, view, finalPage("1", detailedUpsert(t, "detailed", 15, start)))
			if _, err := env.accountDB.DB().ExecContext(ctx, statement); err != nil {
				t.Fatalf("corrupt row: %v", err)
			}
			if _, err := env.cache.ListEvents(ctx, view); !errors.Is(err, appshared.ErrCacheInvalidData) {
				t.Fatalf("ListEvents error = %v, want ErrCacheInvalidData", err)
			}
		})
	}
	t.Run("series template provider without a meeting", func(t *testing.T) {
		t.Parallel()
		env := newCalendarTestEnv(t)
		view := applicationtest.View(env.accountID)
		start := view.Range().Start().Add(9 * time.Hour)
		var template domaincalendar.SeriesTemplatePatch
		template.SetIsAllDay(false)
		commitPages(t, env, view, nextPage("1", domaincalendar.NewSeriesMasterChange(eventIDOf(t, "master"), template)))
		if _, err := env.accountDB.DB().ExecContext(ctx,
			`UPDATE calendar_series_template SET online_meeting_provider = 'teamsForBusiness'`); err != nil {
			t.Fatal(err)
		}
		_, err := env.cache.CommitCalendarDeltaPage(ctx, view, finalPage("2",
			instanceChange(t, "occ-1", "master", start, start.Add(time.Hour))), view.Range().Start())
		if !errors.Is(err, appshared.ErrCacheInvalidData) {
			t.Fatalf("CommitCalendarDeltaPage error = %v, want ErrCacheInvalidData", err)
		}
	})
	pendingCases := map[string]string{
		"reminder on without a lead time":   `UPDATE calendar_pending_event_creation SET reminder_mode = 'on', reminder_minutes = NULL`,
		"reminder off with a lead time":     `UPDATE calendar_pending_event_creation SET reminder_mode = 'off', reminder_minutes = 15`,
		"reminder lead time above maximum":  `UPDATE calendar_pending_event_creation SET reminder_mode = 'on', reminder_minutes = 2147483648`,
		"meeting on without a provider":     `UPDATE calendar_pending_event_creation SET online_meeting_mode = 'on', online_meeting_provider = NULL`,
		"meeting off with a provider":       `UPDATE calendar_pending_event_creation SET online_meeting_mode = 'off', online_meeting_provider = 'teamsForBusiness'`,
		"meeting unspecified with provider": `UPDATE calendar_pending_event_creation SET online_meeting_mode = 'unspecified', online_meeting_provider = 'teamsForBusiness'`,
	}
	for name, statement := range pendingCases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			env := newCalendarTestEnv(t)
			view := applicationtest.View(env.accountID)
			syncViewDelta(t, env, view)
			if _, err := env.cache.StageEventCreation(ctx, applicationtest.Creation(view, "Synthetic")); err != nil {
				t.Fatal(err)
			}
			if _, err := env.accountDB.DB().ExecContext(ctx, statement); err != nil {
				t.Fatalf("corrupt marker: %v", err)
			}
			if _, _, err := env.cache.PendingEventCreation(ctx, env.accountID); !errors.Is(err, appshared.ErrCacheInvalidData) {
				t.Fatalf("PendingEventCreation error = %v, want ErrCacheInvalidData", err)
			}
		})
	}
}
