package calendar_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"einfach-mail/internal/application/applicationtest"
	appcalendar "einfach-mail/internal/application/calendar"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domaincalendar "einfach-mail/internal/domain/calendar"
	domainshared "einfach-mail/internal/domain/shared"
)

func reminderOf(minutes int) domaincalendar.ReminderSetting {
	return domaincalendar.SetReminder(applicationtest.Must(domaincalendar.NewReminder(minutes)))
}

func teamsMeeting() domaincalendar.OnlineMeetingSetting {
	return applicationtest.Must(domaincalendar.EnableOnlineMeeting(domaincalendar.OnlineMeetingProviderTeamsForBusiness))
}

// detailedCreation is a timed creation that requests a reminder and an online meeting.
func (f *calendarFixture) detailedCreation(subject string) domaincalendar.EventCreation {
	base := applicationtest.Creation(f.view, subject)
	draft := base.Draft().WithReminder(reminderOf(15)).WithOnlineMeeting(teamsMeeting())
	return applicationtest.Must(domaincalendar.NewEventCreation(f.view, draft))
}

// sourceWithDetails is an existing event with a 15-minute reminder and no online meeting.
func (f *calendarFixture) sourceWithDetails(t *testing.T) domaincalendar.VersionedEvent {
	var patch domaincalendar.OccurrencePatch
	patch.SetReminder(domaincalendarSome(15))
	event := f.event(t)
	if err := patch.ApplyTo(&event); err != nil {
		panic(fmt.Sprint(err))
	}
	return applicationtest.Versioned(event)
}

func domaincalendarSome(minutes int) domainshared.Option[domaincalendar.Reminder] {
	return domainshared.Some(applicationtest.Must(domaincalendar.NewReminder(minutes)))
}

func TestRequiredActionsAddReminderAndOnlineMeetingOnlyWhenSpecified(t *testing.T) {
	t.Parallel()
	f := newCalendarFixture(t)
	plain := applicationtest.Creation(f.view, "Synthetic plain")
	detailed := f.detailedCreation("Synthetic detailed")
	reminderOnly := applicationtest.Must(domaincalendar.NewEventCreation(
		f.view, plain.Draft().WithReminder(domaincalendar.ClearReminder())))

	cases := []struct {
		name string
		got  []domainaccount.CalendarAction
		want []domainaccount.CalendarAction
	}{
		{"plain creation", appcalendar.RequiredCreateActions(plain),
			[]domainaccount.CalendarAction{domainaccount.CalendarActionCreateEvent}},
		{"reminder only", appcalendar.RequiredCreateActions(reminderOnly),
			[]domainaccount.CalendarAction{
				domainaccount.CalendarActionCreateEvent, domainaccount.CalendarActionWriteEventReminders}},
		{"reminder and meeting", appcalendar.RequiredCreateActions(detailed),
			[]domainaccount.CalendarAction{
				domainaccount.CalendarActionCreateEvent,
				domainaccount.CalendarActionWriteEventReminders,
				domainaccount.CalendarActionWriteOnlineMeetings}},
	}
	source := f.sourceWithDetails(t)
	start, end, _ := source.Occurrence().Time().Timed()
	draft := applicationtest.Must(domaincalendar.NewTimedEventUpdateDraft("Synthetic event", start, end)).
		WithOnlineMeeting(teamsMeeting())
	update := applicationtest.Must(domaincalendar.NewEventUpdate(source, draft))
	cases = append(cases, struct {
		name string
		got  []domainaccount.CalendarAction
		want []domainaccount.CalendarAction
	}{"meeting only update", appcalendar.RequiredUpdateActions(update),
		[]domainaccount.CalendarAction{
			domainaccount.CalendarActionUpdateEvent, domainaccount.CalendarActionWriteOnlineMeetings}})
	for _, tc := range cases {
		if !slices.Equal(tc.got, tc.want) {
			t.Errorf("%s: actions = %v, want %v", tc.name, tc.got, tc.want)
		}
	}
}

func TestReminderAndOnlineMeetingWritesNeedTheirCapabilitiesAndDispatchNothingWithoutThem(t *testing.T) {
	t.Parallel()
	f := newCalendarFixture(t).synced(t)
	f.provider.Capabilities = domainaccount.TimedCalendarCapabilities()
	if _, err := f.workflow.CreateEvent(context.Background(), f.detailedCreation("Synthetic detailed")); !errors.Is(err, appshared.ErrUnsupportedOperation) {
		t.Fatalf("CreateEvent() error = %v", err)
	}
	source := f.sourceWithDetails(t)
	start, end, _ := source.Occurrence().Time().Timed()
	draft := applicationtest.Must(domaincalendar.NewTimedEventUpdateDraft("Synthetic event", start, end)).
		WithReminder(domaincalendar.ClearReminder())
	update := applicationtest.Must(domaincalendar.NewEventUpdate(source, draft))
	if _, err := f.workflow.UpdateEvent(context.Background(), update); !errors.Is(err, appshared.ErrUnsupportedOperation) {
		t.Fatalf("UpdateEvent() error = %v", err)
	}
	if _, err := f.workflow.OnlineMeetingSupport(context.Background()); !errors.Is(err, appshared.ErrUnsupportedOperation) {
		t.Fatalf("OnlineMeetingSupport() error = %v", err)
	}
	if _, found := f.cache.Pending(); found || f.cache.Marked(f.view) || f.writes() != 0 || f.provider.Count("CalendarOnlineMeetingSupport") != 0 {
		t.Fatal("an unsupported write left a marker or reached the provider")
	}
	// A reminder-free creation stays available without either capability.
	if _, err := f.workflow.CreateEvent(context.Background(), applicationtest.Creation(f.view, "Synthetic plain")); err != nil {
		t.Fatalf("plain CreateEvent() error = %v", err)
	}
}

func TestCreateEventWithReminderAndOnlineMeetingCachesTheConfirmedEvent(t *testing.T) {
	t.Parallel()
	f := newCalendarFixture(t).synced(t)
	markedAtDispatch := false
	f.provider.CreateFn = func(sent domaincalendar.EventCreation) (domaincalendar.Occurrence, error) {
		_, markedAtDispatch = f.cache.Pending()
		return applicationtest.CreatedOccurrence(sent, "created"), nil
	}
	outcome, err := f.workflow.CreateEvent(context.Background(), f.detailedCreation("Synthetic detailed"))
	if err != nil || outcome.Kind != appcalendar.CreationCached || outcome.OnlineMeetingNotEnabled {
		t.Fatalf("CreateEvent() = (%+v, %v), want a cached event with its meeting", outcome, err)
	}
	if !markedAtDispatch {
		t.Fatal("creation marker was not committed before dispatch")
	}
	if !outcome.Event.Reminder().IsSome() || !outcome.Event.IsOnlineMeeting() {
		t.Error("the confirmed event lost its reminder or meeting")
	}
}

func TestCreateEventRejectsAConfirmationThatDropsTheReminder(t *testing.T) {
	t.Parallel()
	f := newCalendarFixture(t).synced(t)
	f.provider.CreateFn = func(sent domaincalendar.EventCreation) (domaincalendar.Occurrence, error) {
		return applicationtest.CreatedOccurrence(applicationtest.Must(domaincalendar.NewEventCreation(
			f.view, sent.Draft().WithReminder(reminderOf(5)))), "created"), nil
	}
	if _, err := f.workflow.CreateEvent(context.Background(), f.detailedCreation("Synthetic detailed")); !errors.Is(err, appcalendar.ErrInvalidConfirmation) {
		t.Fatalf("CreateEvent() error = %v, want ErrInvalidConfirmation", err)
	}
}

func TestCreateEventAcceptsAServerThatDeclinedTheOnlineMeeting(t *testing.T) {
	t.Parallel()
	f := newCalendarFixture(t).synced(t)
	f.provider.CreateFn = func(sent domaincalendar.EventCreation) (domaincalendar.Occurrence, error) {
		return applicationtest.WithoutOnlineMeeting(applicationtest.CreatedOccurrence(sent, "created")), nil
	}
	outcome, err := f.workflow.CreateEvent(context.Background(), f.detailedCreation("Synthetic detailed"))
	if err != nil || outcome.Kind != appcalendar.CreationCached || !outcome.OnlineMeetingNotEnabled {
		t.Fatalf("CreateEvent() = (%+v, %v), want cached with OnlineMeetingNotEnabled", outcome, err)
	}
	if outcome.Event.IsOnlineMeeting() {
		t.Error("the declined event reports an online meeting")
	}
	if _, found := f.cache.Pending(); found {
		t.Fatal("a declined online meeting left the creation marker behind")
	}
}

func TestDeclinedOnlineMeetingNeverMasksOtherMismatches(t *testing.T) {
	t.Parallel()
	f := newCalendarFixture(t).synced(t)
	f.provider.CreateFn = func(sent domaincalendar.EventCreation) (domaincalendar.Occurrence, error) {
		wrongReminder := applicationtest.Must(domaincalendar.NewEventCreation(
			f.view, sent.Draft().WithReminder(reminderOf(5))))
		return applicationtest.WithoutOnlineMeeting(applicationtest.CreatedOccurrence(wrongReminder, "created")), nil
	}
	if _, err := f.workflow.CreateEvent(context.Background(), f.detailedCreation("Synthetic detailed")); !errors.Is(err, appcalendar.ErrInvalidConfirmation) {
		t.Fatalf("CreateEvent() error = %v, want ErrInvalidConfirmation", err)
	}
	g := newCalendarFixture(t).synced(t)
	disabled := applicationtest.Must(domaincalendar.NewEventCreation(g.view,
		applicationtest.Creation(g.view, "Synthetic plain").Draft().WithOnlineMeeting(domaincalendar.DisableOnlineMeeting())))
	g.provider.CreateFn = func(sent domaincalendar.EventCreation) (domaincalendar.Occurrence, error) {
		return applicationtest.CreatedOccurrence(sent, "created"), nil
	}
	if outcome, err := g.workflow.CreateEvent(context.Background(), disabled); err != nil || outcome.OnlineMeetingNotEnabled {
		t.Fatalf("CreateEvent() = (%+v, %v), a disabled meeting is not a declined one", outcome, err)
	}
}

func TestRecoveringACreationAlsoAcceptsADeclinedOnlineMeeting(t *testing.T) {
	t.Parallel()
	f := newCalendarFixture(t).synced(t)
	creation := f.detailedCreation("Synthetic detailed")
	f.provider.CreateFn = func(domaincalendar.EventCreation) (domaincalendar.Occurrence, error) {
		return domaincalendar.Occurrence{}, appcalendar.ErrCreationOutcomeUnknown
	}
	if _, err := f.workflow.CreateEvent(context.Background(), creation); !errors.Is(err, appcalendar.ErrCreationOutcomeUnknown) {
		t.Fatalf("CreateEvent() error = %v", err)
	}
	f.provider.RecoverFn = func(sent domaincalendar.EventCreation) (domaincalendar.Occurrence, error) {
		return applicationtest.WithoutOnlineMeeting(applicationtest.CreatedOccurrence(sent, "recovered")), nil
	}
	outcome, err := f.workflow.RecoverEventCreation(context.Background(), creation)
	if err != nil || outcome.Kind != appcalendar.CreationCached || !outcome.OnlineMeetingNotEnabled {
		t.Fatalf("RecoverEventCreation() = (%+v, %v)", outcome, err)
	}
	if _, found := f.cache.Pending(); found {
		t.Fatal("recovery left the creation marker behind")
	}
}

func TestRecoveryOnlyMatchesTheSameReminderAndOnlineMeeting(t *testing.T) {
	t.Parallel()
	f := newCalendarFixture(t).synced(t)
	creation := f.detailedCreation("Synthetic detailed")
	f.provider.CreateFn = func(domaincalendar.EventCreation) (domaincalendar.Occurrence, error) {
		return domaincalendar.Occurrence{}, appcalendar.ErrCreationOutcomeUnknown
	}
	if _, err := f.workflow.CreateEvent(context.Background(), creation); !errors.Is(err, appcalendar.ErrCreationOutcomeUnknown) {
		t.Fatalf("CreateEvent() error = %v", err)
	}
	restore := func(draft domaincalendar.EventDraft) domaincalendar.EventCreation {
		return applicationtest.Must(domaincalendar.RestoreEventCreation(creation.ID(), f.view, draft))
	}
	for name, other := range map[string]domaincalendar.EventCreation{
		"other reminder": restore(creation.Draft().WithReminder(reminderOf(30))),
		"no reminder":    restore(creation.Draft().WithReminder(domaincalendar.ReminderSetting{})),
		"meeting off":    restore(creation.Draft().WithOnlineMeeting(domaincalendar.DisableOnlineMeeting())),
		"no meeting":     restore(creation.Draft().WithOnlineMeeting(domaincalendar.OnlineMeetingSetting{})),
	} {
		if _, err := f.workflow.RecoverEventCreation(context.Background(), other); !errors.Is(err, appcalendar.ErrPendingCreationNotFound) {
			t.Errorf("%s: RecoverEventCreation() error = %v, want ErrPendingCreationNotFound", name, err)
		}
	}
	if f.provider.Count("RecoverEventCreation") != 0 {
		t.Error("a different creation reached the provider")
	}
}

func TestRejectedOnlineMeetingCreationKeepsTheRejectionAndClearsTheMarker(t *testing.T) {
	t.Parallel()
	f := newCalendarFixture(t).synced(t)
	f.provider.CreateFn = func(domaincalendar.EventCreation) (domaincalendar.Occurrence, error) {
		return domaincalendar.Occurrence{}, fmt.Errorf("%w: %w", appcalendar.ErrEventCreationRejected, appcalendar.ErrOnlineMeetingRejected)
	}
	outcome, err := f.workflow.CreateEvent(context.Background(), f.detailedCreation("Synthetic detailed"))
	if err != nil || outcome.Kind != appcalendar.CreationRejected {
		t.Fatalf("CreateEvent() = (%+v, %v), want rejected", outcome, err)
	}
	if !errors.Is(outcome.RejectionErr, appcalendar.ErrOnlineMeetingRejected) ||
		!errors.Is(outcome.RejectionErr, appcalendar.ErrEventCreationRejected) {
		t.Errorf("RejectionErr = %v", outcome.RejectionErr)
	}
	if _, found := f.cache.Pending(); found || f.cache.Marked(f.view) {
		t.Fatal("a rejected online meeting left a marker behind")
	}
}

func TestUpdateEventWithReminderAndOnlineMeetingChanges(t *testing.T) {
	t.Parallel()
	f := newCalendarFixture(t).synced(t)
	source := f.sourceWithDetails(t)
	start, end, _ := source.Occurrence().Time().Timed()
	draft := applicationtest.Must(domaincalendar.NewTimedEventUpdateDraft("Synthetic event", start, end)).
		WithReminder(reminderOf(60)).WithOnlineMeeting(teamsMeeting())
	update := applicationtest.Must(domaincalendar.NewEventUpdate(source, draft))

	outcome, err := f.workflow.UpdateEvent(context.Background(), update)
	if err != nil || outcome.CacheErr != nil || outcome.OnlineMeetingNotEnabled {
		t.Fatalf("UpdateEvent() = (%+v, %v)", outcome, err)
	}
	if outcome.Event.Reminder() != domaincalendarSome(60) || !outcome.Event.IsOnlineMeeting() {
		t.Error("the updated event lost the requested reminder or meeting")
	}

	g := newCalendarFixture(t).synced(t)
	g.provider.UpdateFn = func(sent domaincalendar.EventUpdate) (domaincalendar.Occurrence, error) {
		return applicationtest.WithoutOnlineMeeting(applicationtest.UpdatedOccurrence(sent)), nil
	}
	declined, err := g.workflow.UpdateEvent(context.Background(), applicationtest.Must(
		domaincalendar.NewEventUpdate(g.sourceWithDetails(t), draft)))
	if err != nil || !declined.OnlineMeetingNotEnabled || declined.CacheErr != nil || declined.Event.IsOnlineMeeting() {
		t.Fatalf("declined UpdateEvent() = (%+v, %v)", declined, err)
	}
	if g.cache.Marked(g.view) {
		t.Fatal("a declined online meeting left the write marker behind")
	}

	h := newCalendarFixture(t).synced(t)
	h.provider.UpdateFn = func(sent domaincalendar.EventUpdate) (domaincalendar.Occurrence, error) {
		return h.sourceWithDetails(t).Occurrence(), nil // reminder and meeting both missing
	}
	if _, err := h.workflow.UpdateEvent(context.Background(), applicationtest.Must(
		domaincalendar.NewEventUpdate(h.sourceWithDetails(t), draft))); !errors.Is(err, appcalendar.ErrInvalidUpdateConfirmation) {
		t.Fatalf("mismatched UpdateEvent() error = %v, want ErrInvalidUpdateConfirmation", err)
	}
}

func TestRejectedOnlineMeetingUpdateClearsTheMarkerSoTheUserCanRetry(t *testing.T) {
	t.Parallel()
	f := newCalendarFixture(t).synced(t)
	source := f.sourceWithDetails(t)
	start, end, _ := source.Occurrence().Time().Timed()
	draft := applicationtest.Must(domaincalendar.NewTimedEventUpdateDraft("Synthetic event", start, end)).
		WithOnlineMeeting(teamsMeeting())
	update := applicationtest.Must(domaincalendar.NewEventUpdate(source, draft))
	f.provider.UpdateFn = func(domaincalendar.EventUpdate) (domaincalendar.Occurrence, error) {
		return domaincalendar.Occurrence{}, fmt.Errorf("%w: %w", appcalendar.ErrEventUpdateRejected, appcalendar.ErrOnlineMeetingRejected)
	}
	if _, err := f.workflow.UpdateEvent(context.Background(), update); !errors.Is(err, appcalendar.ErrOnlineMeetingRejected) ||
		!errors.Is(err, appcalendar.ErrEventUpdateRejected) {
		t.Fatalf("UpdateEvent() error = %v", err)
	}
	if f.cache.Marked(f.view) {
		t.Fatal("a rejected update left the write marker behind")
	}
	retry := applicationtest.Must(domaincalendar.NewEventUpdate(source,
		applicationtest.Must(domaincalendar.NewTimedEventUpdateDraft("Synthetic event", start, end)).
			WithReminder(reminderOf(5))))
	f.provider.UpdateFn = nil
	if _, err := f.workflow.UpdateEvent(context.Background(), retry); err != nil {
		t.Fatalf("a retry without the meeting failed: %v", err)
	}
}

func TestOnlineMeetingSupportIsAReadOnlyQueryThatNeedsNoSync(t *testing.T) {
	t.Parallel()
	f := newCalendarFixture(t) // never synced: writes would be blocked
	support, err := f.workflow.OnlineMeetingSupport(context.Background())
	if err != nil || !support.Allowed() {
		t.Fatalf("OnlineMeetingSupport() = (%v, %v)", support, err)
	}
	if f.cache.Marked(f.view) || f.writes() != 0 || f.provider.Count("CalendarOnlineMeetingSupport") != 1 {
		t.Fatal("the support query marked the cache or counted as a write")
	}
	f.provider.OnlineMeetingSupport = domaincalendar.UnsupportedOnlineMeetings()
	if support, err := f.workflow.OnlineMeetingSupport(context.Background()); err != nil || support.Allowed() {
		t.Fatalf("unsupported tenant = (%v, %v)", support, err)
	}
	f.provider.OnlineMeetingSupportErr = appshared.ErrServiceUnavailable
	if _, err := f.workflow.OnlineMeetingSupport(context.Background()); !errors.Is(err, appshared.ErrServiceUnavailable) {
		t.Fatalf("provider failure error = %v", err)
	}
}
