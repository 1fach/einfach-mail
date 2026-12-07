package calendar_test

import (
	"errors"
	"testing"
	"time"

	"einfach-mail/internal/domain/calendar"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/domain/shared/redacttest"
)

func patchedOccurrence(t *testing.T, patch calendar.OccurrencePatch) calendar.Occurrence {
	t.Helper()
	patch.SetTime(timePatch(timestamp(9), timestamp(10), false))
	occurrence, err := patch.NewOccurrence(viewForAccount(t, "synthetic-account"), eventID(t, "synthetic-event"))
	if err != nil {
		t.Fatal(err)
	}
	return occurrence
}

func teams() shared.Option[calendar.OnlineMeetingProvider] {
	return shared.Some(calendar.OnlineMeetingProviderTeamsForBusiness)
}

func TestNewOccurrenceCarriesReminderAndOnlineMeeting(t *testing.T) {
	t.Parallel()
	var patch calendar.OccurrencePatch
	patch.SetReminder(shared.Some(reminder(t, 15)))
	patch.SetOnlineMeeting(true)
	patch.SetOnlineMeetingProvider(teams())
	occurrence := patchedOccurrence(t, patch)
	if occurrence.Reminder() != shared.Some(reminder(t, 15)) || !occurrence.IsOnlineMeeting() ||
		occurrence.OnlineMeetingProvider() != teams() {
		t.Errorf("reminder %v, online %v, provider %v",
			occurrence.Reminder(), occurrence.IsOnlineMeeting(), occurrence.OnlineMeetingProvider())
	}
	plain := patchedOccurrence(t, calendar.OccurrencePatch{})
	if plain.Reminder().IsSome() || plain.IsOnlineMeeting() || plain.OnlineMeetingProvider().IsSome() {
		t.Error("an occurrence without the fields must have no reminder or online meeting")
	}
}

func TestOccurrencePatchChangesOnlyTheFieldsItSets(t *testing.T) {
	t.Parallel()
	var seed calendar.OccurrencePatch
	seed.SetReminder(shared.Some(reminder(t, 15)))
	seed.SetOnlineMeeting(true)
	seed.SetOnlineMeetingProvider(teams())
	occurrence := patchedOccurrence(t, seed)

	var empty calendar.OccurrencePatch
	if err := empty.ApplyTo(&occurrence); err != nil {
		t.Fatal(err)
	}
	if occurrence.Reminder() != shared.Some(reminder(t, 15)) || !occurrence.IsOnlineMeeting() || !occurrence.OnlineMeetingProvider().IsSome() {
		t.Error("an empty patch changed the reminder or online meeting")
	}

	var clear calendar.OccurrencePatch
	clear.SetReminder(shared.None[calendar.Reminder]())
	if err := clear.ApplyTo(&occurrence); err != nil {
		t.Fatal(err)
	}
	if occurrence.Reminder().IsSome() || !occurrence.IsOnlineMeeting() {
		t.Error("clearing the reminder must not touch the online meeting")
	}

	var off calendar.OccurrencePatch
	off.SetOnlineMeeting(false)
	if err := off.ApplyTo(&occurrence); err != nil {
		t.Fatal(err)
	}
	if occurrence.IsOnlineMeeting() || occurrence.OnlineMeetingProvider().IsSome() {
		t.Error("turning the meeting off must clear its provider")
	}
}

func TestOccurrencePatchReminderMinutesOnlyReplaceAReminderThatIsOn(t *testing.T) {
	t.Parallel()
	var seed calendar.OccurrencePatch
	seed.SetReminder(shared.Some(reminder(t, 15)))
	withReminder := patchedOccurrence(t, seed)
	without := patchedOccurrence(t, calendar.OccurrencePatch{})

	var minutes calendar.OccurrencePatch
	minutes.SetReminderMinutesIfOn(reminder(t, 60))
	if err := minutes.ApplyTo(&withReminder); err != nil {
		t.Fatal(err)
	}
	if withReminder.Reminder() != shared.Some(reminder(t, 60)) {
		t.Errorf("reminder = %v, want 60 minutes", withReminder.Reminder())
	}
	if err := minutes.ApplyTo(&without); err != nil {
		t.Fatal(err)
	}
	if without.Reminder().IsSome() {
		t.Error("a lead time alone turned a reminder on")
	}
	if created := patchedOccurrence(t, minutes); created.Reminder().IsSome() {
		t.Error("a lead time alone created a reminder on a new occurrence")
	}

	var explicit calendar.OccurrencePatch
	explicit.SetReminderMinutesIfOn(reminder(t, 60))
	explicit.SetReminder(shared.Some(reminder(t, 5)))
	if err := explicit.ApplyTo(&without); err != nil {
		t.Fatal(err)
	}
	if without.Reminder() != shared.Some(reminder(t, 5)) {
		t.Errorf("a later SetReminder must win, got %v", without.Reminder())
	}
}

func TestOccurrencePatchNeverLeavesAProviderOnAnOfflineEvent(t *testing.T) {
	t.Parallel()
	var providerOnly calendar.OccurrencePatch
	providerOnly.SetOnlineMeetingProvider(teams())
	if created := patchedOccurrence(t, providerOnly); created.OnlineMeetingProvider().IsSome() {
		t.Error("a provider without a meeting was kept")
	}
	var offThenProvider calendar.OccurrencePatch
	offThenProvider.SetOnlineMeeting(false)
	offThenProvider.SetOnlineMeetingProvider(teams())
	if created := patchedOccurrence(t, offThenProvider); created.OnlineMeetingProvider().IsSome() {
		t.Error("a provider on an offline event was kept")
	}
	var onWithProvider calendar.OccurrencePatch
	onWithProvider.SetOnlineMeetingProvider(teams())
	onWithProvider.SetOnlineMeeting(true)
	if created := patchedOccurrence(t, onWithProvider); created.OnlineMeetingProvider() != teams() {
		t.Error("the provider of an online meeting was dropped")
	}
}

func TestOccurrenceAndPatchHideReminderAndMeetingInFormatting(t *testing.T) {
	t.Parallel()
	var patch calendar.OccurrencePatch
	patch.SetReminder(shared.Some(reminder(t, 4242)))
	patch.SetOnlineMeeting(true)
	patch.SetOnlineMeetingProvider(teams())
	occurrence := patchedOccurrence(t, patch)
	for _, value := range []any{patch, occurrence, occurrence.Reminder()} {
		redacttest.AssertHides(t, value, "4242")
	}
}

func TestSeriesTemplateCarriesReminderAndOnlineMeetingToInstances(t *testing.T) {
	t.Parallel()
	var patch calendar.SeriesTemplatePatch
	patch.SetIsAllDay(false)
	patch.SetReminder(shared.Some(reminder(t, 30)))
	patch.SetOnlineMeeting(true)
	patch.SetOnlineMeetingProvider(teams())
	template, err := patch.NewTemplate()
	if err != nil {
		t.Fatal(err)
	}
	if template.Reminder() != shared.Some(reminder(t, 30)) || !template.IsOnlineMeeting() || template.OnlineMeetingProvider() != teams() {
		t.Errorf("template = %v %v %v", template.Reminder(), template.IsOnlineMeeting(), template.OnlineMeetingProvider())
	}
	instance, err := calendar.NewSeriesInstance(eventID(t, "synthetic-master"), timestamp(9), timestamp(10))
	if err != nil {
		t.Fatal(err)
	}
	occurrence, err := template.Instance(viewForAccount(t, "synthetic-account"), eventID(t, "synthetic-event"), instance)
	if err != nil {
		t.Fatal(err)
	}
	if occurrence.Reminder() != template.Reminder() || !occurrence.IsOnlineMeeting() || occurrence.OnlineMeetingProvider() != teams() {
		t.Error("the instance lost the series reminder or online meeting")
	}

	var update calendar.SeriesTemplatePatch
	update.SetReminderMinutesIfOn(reminder(t, 10))
	update.SetOnlineMeeting(false)
	update.ApplyTo(&template)
	if template.Reminder() != shared.Some(reminder(t, 10)) || template.IsOnlineMeeting() || template.OnlineMeetingProvider().IsSome() {
		t.Errorf("updated template = %v %v %v", template.Reminder(), template.IsOnlineMeeting(), template.OnlineMeetingProvider())
	}
	redacttest.AssertHides(t, patch, "teamsForBusiness", "TeamsForBusiness")
}

func TestEventDraftDefaultsToUnspecifiedAndKeepsRequestedSettingsImmutably(t *testing.T) {
	t.Parallel()
	base := draftAssumingUTC(t, "Planning", local(t, 2030, time.January, 8, 9, 0), local(t, 2030, time.January, 8, 10, 0))
	if base.Reminder().IsSpecified() || base.OnlineMeeting().IsSpecified() {
		t.Error("a new draft must request neither a reminder nor an online meeting")
	}
	meeting, err := calendar.EnableOnlineMeeting(calendar.OnlineMeetingProviderTeamsForBusiness)
	if err != nil {
		t.Fatal(err)
	}
	configured := base.WithReminder(calendar.SetReminder(reminder(t, 15))).WithOnlineMeeting(meeting)
	if configured.Reminder() != calendar.SetReminder(reminder(t, 15)) || configured.OnlineMeeting() != meeting {
		t.Error("the draft lost the requested settings")
	}
	if base.Reminder().IsSpecified() || base.OnlineMeeting().IsSpecified() {
		t.Error("WithReminder or WithOnlineMeeting changed the original draft")
	}
	if configured.Subject() != "Planning" {
		t.Error("the settings replaced the subject")
	}
}

func occurrenceWith(t *testing.T, reminderMinutes shared.Option[calendar.Reminder], online bool) calendar.Occurrence {
	t.Helper()
	var patch calendar.OccurrencePatch
	patch.SetSubject(shared.Some("Planning"))
	patch.SetReminder(reminderMinutes)
	patch.SetOnlineMeeting(online)
	return patchedOccurrence(t, patch)
}

func TestEventUpdateCountsAReminderOrOnlineMeetingChangeAsAChange(t *testing.T) {
	t.Parallel()
	source := calendar.NewVersionedEvent(
		occurrenceWith(t, shared.Some(reminder(t, 15)), false), version(t, "version-1"))
	same := updateDraft(t, "Planning", timestamp(9), timestamp(10))
	meeting, err := calendar.EnableOnlineMeeting(calendar.OnlineMeetingProviderTeamsForBusiness)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name    string
		draft   calendar.EventUpdateDraft
		changes bool
	}{
		{"unspecified settings", same, false},
		{"same reminder", same.WithReminder(calendar.SetReminder(reminder(t, 15))), false},
		{"other reminder", same.WithReminder(calendar.SetReminder(reminder(t, 30))), true},
		{"cleared reminder", same.WithReminder(calendar.ClearReminder()), true},
		{"meeting already off", same.WithOnlineMeeting(calendar.DisableOnlineMeeting()), false},
		{"meeting turned on", same.WithOnlineMeeting(meeting), true},
	}
	for _, tc := range cases {
		_, err := calendar.NewEventUpdate(source, tc.draft)
		if tc.changes != (err == nil) {
			t.Errorf("%s: NewEventUpdate error = %v, want change %v", tc.name, err, tc.changes)
		}
		if !tc.changes && !errors.Is(err, calendar.ErrNoEventChanges) {
			t.Errorf("%s: error = %v", tc.name, err)
		}
	}
}

func TestEventUpdateConfirmationChecksReminderAndOnlineMeeting(t *testing.T) {
	t.Parallel()
	source := calendar.NewVersionedEvent(occurrenceWith(t, shared.None[calendar.Reminder](), false), version(t, "version-1"))
	meeting, err := calendar.EnableOnlineMeeting(calendar.OnlineMeetingProviderTeamsForBusiness)
	if err != nil {
		t.Fatal(err)
	}
	draft := updateDraft(t, "Planning", timestamp(9), timestamp(10)).
		WithReminder(calendar.SetReminder(reminder(t, 15))).
		WithOnlineMeeting(meeting)
	update, err := calendar.NewEventUpdate(source, draft)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name                string
		event               calendar.Occurrence
		confirms, confirmed bool
	}{
		{"everything applied", occurrenceWith(t, shared.Some(reminder(t, 15)), true), true, false},
		{"meeting declined by policy", occurrenceWith(t, shared.Some(reminder(t, 15)), false), false, true},
		{"reminder missing", occurrenceWith(t, shared.None[calendar.Reminder](), true), false, false},
		{"other reminder", occurrenceWith(t, shared.Some(reminder(t, 30)), true), false, false},
		{"reminder and meeting missing", occurrenceWith(t, shared.None[calendar.Reminder](), false), false, false},
	}
	for _, tc := range cases {
		if got := update.Confirms(tc.event); got != tc.confirms {
			t.Errorf("%s: Confirms() = %v, want %v", tc.name, got, tc.confirms)
		}
		if got := update.ConfirmsWithoutOnlineMeeting(tc.event); got != tc.confirmed {
			t.Errorf("%s: ConfirmsWithoutOnlineMeeting() = %v, want %v", tc.name, got, tc.confirmed)
		}
	}

	other := occurrenceWith(t, shared.Some(reminder(t, 15)), false)
	var patch calendar.OccurrencePatch
	patch.SetSubject(shared.Some("Planning"))
	patch.SetReminder(shared.Some(reminder(t, 15)))
	patch.SetTime(timePatch(timestamp(9), timestamp(10), false))
	foreign, err := patch.NewOccurrence(viewForAccount(t, "synthetic-other-account"), eventID(t, "synthetic-event"))
	if err != nil {
		t.Fatal(err)
	}
	if update.ConfirmsWithoutOnlineMeeting(foreign) {
		t.Error("an event of another account was confirmed")
	}
	if !update.ConfirmsWithoutOnlineMeeting(other) {
		t.Error("the same event without a meeting must be confirmed")
	}

	offUpdate, err := calendar.NewEventUpdate(
		calendar.NewVersionedEvent(occurrenceWith(t, shared.None[calendar.Reminder](), true), version(t, "version-1")),
		updateDraft(t, "Planning", timestamp(9), timestamp(10)).WithOnlineMeeting(calendar.DisableOnlineMeeting()),
	)
	if err != nil {
		t.Fatal(err)
	}
	if offUpdate.ConfirmsWithoutOnlineMeeting(occurrenceWith(t, shared.None[calendar.Reminder](), false)) {
		t.Error("turning a meeting off must not use the declined-meeting confirmation")
	}
}
