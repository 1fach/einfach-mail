package calendar_test

import (
	"errors"
	"testing"
	"time"

	"einfach-mail/internal/domain/calendar"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/domain/shared/redacttest"
)

func seriesMaster(t *testing.T, subject, zone string) calendar.SeriesMaster {
	t.Helper()
	master, err := calendar.NewSeriesMaster(calendar.SeriesMasterInput{
		Reference:  viewForAccount(t, "synthetic-account"),
		ID:         eventID(t, "synthetic-master"),
		Subject:    subject,
		Time:       mustTimed(t, timestamp(9), timestamp(10)),
		Recurrence: weeklyRecurrence(t, date(t, 2030, time.January, 8), zone),
	})
	if err != nil {
		t.Fatal(err)
	}
	return master
}

func mustTimed(t *testing.T, start, end time.Time) calendar.OccurrenceTime {
	t.Helper()
	value, err := calendar.NewTimedOccurrence(start, end)
	if err != nil {
		t.Fatal(err)
	}
	return value
}

func versionedMaster(t *testing.T, zone string) calendar.VersionedSeriesMaster {
	t.Helper()
	return calendar.NewVersionedSeriesMaster(seriesMaster(t, "Standup", zone), version(t, "version-1"))
}

func scheduleDraft(t *testing.T, subject string, start, end time.Time, recurrence calendar.Recurrence) calendar.SeriesMasterUpdateDraft {
	t.Helper()
	draft, err := calendar.NewTimedSeriesMasterUpdateDraft(calendar.TimedSeriesMasterUpdateInput{
		Subject:    subject,
		LocalStart: local(t, 2030, time.January, 8, start.Hour(), 0),
		LocalEnd:   local(t, 2030, time.January, 8, end.Hour(), 0),
		TimeZone:   "UTC",
		Start:      start,
		End:        end,
		Recurrence: recurrence,
	})
	if err != nil {
		t.Fatal(err)
	}
	return draft
}

func TestNewSeriesMasterValidatesItsValues(t *testing.T) {
	t.Parallel()
	valid := calendar.SeriesMasterInput{
		Reference:  viewForAccount(t, "synthetic-account"),
		ID:         eventID(t, "synthetic-master"),
		Subject:    "  Standup  ",
		Time:       mustTimed(t, timestamp(9), timestamp(10)),
		Recurrence: weeklyRecurrence(t, date(t, 2030, time.January, 8), "UTC"),
	}
	master, err := calendar.NewSeriesMaster(valid)
	if err != nil || master.Subject() != "Standup" || master.ID() != valid.ID || master.Recurrence().IsZero() {
		t.Fatalf("master = %v, error = %v", master.Subject(), err)
	}
	for name, mutate := range map[string]func(*calendar.SeriesMasterInput){
		"blank subject":   func(i *calendar.SeriesMasterInput) { i.Subject = " " },
		"control subject": func(i *calendar.SeriesMasterInput) { i.Subject = "a\nb" },
		"unset time":      func(i *calendar.SeriesMasterInput) { i.Time = calendar.OccurrenceTime{} },
		"zero recurrence": func(i *calendar.SeriesMasterInput) { i.Recurrence = calendar.Recurrence{} },
	} {
		input := valid
		mutate(&input)
		if _, err := calendar.NewSeriesMaster(input); !errors.Is(err, calendar.ErrInvalidSeriesMaster) {
			t.Errorf("%s: error = %v", name, err)
		}
	}
}

func TestSeriesMasterUpdateDraftsEnforceTheirRecurrenceStart(t *testing.T) {
	t.Parallel()
	recurrence := weeklyRecurrence(t, date(t, 2030, time.January, 8), "UTC")
	bad := map[string]calendar.TimedSeriesMasterUpdateInput{
		"blank subject":    {Subject: " ", Recurrence: recurrence},
		"other start date": {Subject: "Standup", Recurrence: weeklyRecurrence(t, date(t, 2030, time.January, 9), "UTC")},
		"other zone":       {Subject: "Standup", Recurrence: weeklyRecurrence(t, date(t, 2030, time.January, 8), "Europe/Berlin")},
		"zero recurrence":  {Subject: "Standup"},
		"unordered local":  {Subject: "Standup", Recurrence: recurrence, LocalStart: local(t, 2030, time.January, 8, 10, 0), LocalEnd: local(t, 2030, time.January, 8, 9, 0)},
	}
	for name, input := range bad {
		input.TimeZone = "UTC"
		input.Start, input.End = timestamp(9), timestamp(10)
		if input.LocalStart == (calendar.LocalDateTime{}) {
			input.LocalStart, input.LocalEnd = local(t, 2030, time.January, 8, 9, 0), local(t, 2030, time.January, 8, 10, 0)
		}
		if _, err := calendar.NewTimedSeriesMasterUpdateDraft(input); !errors.Is(err, calendar.ErrInvalidSeriesMasterUpdateDraft) {
			t.Errorf("%s: error = %v", name, err)
		}
	}
	day := date(t, 2030, time.January, 8)
	if _, err := calendar.NewAllDaySeriesMasterUpdateDraft("Holiday", day, date(t, 2030, time.January, 9), weeklyRecurrence(t, day, "Europe/Berlin")); !errors.Is(err, calendar.ErrInvalidSeriesMasterUpdateDraft) {
		t.Errorf("all-day draft in a local zone: error = %v", err)
	}
	if _, err := calendar.NewAllDaySeriesMasterUpdateDraft("Holiday", day, day, weeklyRecurrence(t, day, "UTC")); !errors.Is(err, calendar.ErrInvalidSeriesMasterUpdateDraft) {
		t.Errorf("empty all-day range: error = %v", err)
	}
	if _, err := calendar.NewAllDaySeriesMasterUpdateDraft("Holiday", day, date(t, 2030, time.January, 9), weeklyRecurrence(t, day, "UTC")); err != nil {
		t.Errorf("valid all-day draft: %v", err)
	}
}

func TestSeriesMasterUpdateRequiresAChange(t *testing.T) {
	t.Parallel()
	source := versionedMaster(t, "UTC")
	same := scheduleDraft(t, "Standup", timestamp(9), timestamp(10), source.Master().Recurrence())
	if _, err := calendar.NewSeriesMasterUpdate(source, same); !errors.Is(err, calendar.ErrNoEventChanges) {
		t.Fatalf("an identical draft: error = %v", err)
	}
	template, err := calendar.NewSeriesMasterTemplateUpdateDraft(source.Master(), "Standup")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := calendar.NewSeriesMasterUpdate(source, template); !errors.Is(err, calendar.ErrNoEventChanges) {
		t.Fatalf("an identical template draft: error = %v", err)
	}
	if _, err := calendar.NewSeriesMasterTemplateUpdateDraft(source.Master(), " "); !errors.Is(err, calendar.ErrInvalidSeriesMasterUpdateDraft) {
		t.Errorf("blank template subject: error = %v", err)
	}
	reminder, _ := calendar.NewReminder(15)
	renamed, _ := calendar.NewSeriesMasterTemplateUpdateDraft(source.Master(), "Renamed")
	for name, draft := range map[string]calendar.SeriesMasterUpdateDraft{
		"subject":  renamed,
		"reminder": template.WithReminder(calendar.SetReminder(reminder)),
	} {
		if _, err := calendar.NewSeriesMasterUpdate(source, draft); err != nil {
			t.Errorf("%s: error = %v", name, err)
		}
	}
	// The source has no online meeting, so turning it off asks for nothing new.
	if _, err := calendar.NewSeriesMasterUpdate(source, template.WithOnlineMeeting(calendar.DisableOnlineMeeting())); !errors.Is(err, calendar.ErrNoEventChanges) {
		t.Errorf("online meeting off on a series without one: error = %v", err)
	}
}

func TestSeriesMasterUpdateChangesScheduleOnlyWhenTimeOrRecurrenceChange(t *testing.T) {
	t.Parallel()
	source := versionedMaster(t, "W. Europe Standard Time")
	template, _ := calendar.NewSeriesMasterTemplateUpdateDraft(source.Master(), "Renamed")
	if template.TimeZone() != "W. Europe Standard Time" {
		t.Errorf("a template draft must keep the server's zone, got %q", template.TimeZone())
	}
	renamed, err := calendar.NewSeriesMasterUpdate(source, template)
	if err != nil {
		t.Fatal(err)
	}
	if renamed.ChangesSchedule() {
		t.Error("renaming a series with a Windows zone must not change its schedule")
	}

	utcSource := versionedMaster(t, "UTC")
	moved, err := calendar.NewSeriesMasterUpdate(utcSource,
		scheduleDraft(t, "Standup", timestamp(11), timestamp(12), utcSource.Master().Recurrence()))
	if err != nil || !moved.ChangesSchedule() {
		t.Fatalf("moved: changes schedule = %v, error = %v", moved.ChangesSchedule(), err)
	}
	pattern, _ := calendar.NewDailyRecurrencePattern(2)
	repeated, _ := calendar.NewRecurrence(pattern, utcSource.Master().Recurrence().Range())
	repatterned, err := calendar.NewSeriesMasterUpdate(utcSource, scheduleDraft(t, "Standup", timestamp(9), timestamp(10), repeated))
	if err != nil || !repatterned.ChangesSchedule() {
		t.Fatalf("repatterned: changes schedule = %v, error = %v", repatterned.ChangesSchedule(), err)
	}
}

func TestSeriesMasterUpdateConfirmation(t *testing.T) {
	t.Parallel()
	source := versionedMaster(t, "UTC")
	meeting, err := calendar.EnableOnlineMeeting(calendar.OnlineMeetingProviderTeamsForBusiness)
	if err != nil {
		t.Fatal(err)
	}
	draft := scheduleDraft(t, "Renamed", timestamp(9), timestamp(10), source.Master().Recurrence()).WithOnlineMeeting(meeting)
	update, err := calendar.NewSeriesMasterUpdate(source, draft)
	if err != nil {
		t.Fatal(err)
	}
	build := func(mutate func(*calendar.SeriesMasterInput)) calendar.SeriesMaster {
		input := calendar.SeriesMasterInput{
			Reference: source.Master().Reference(), ID: source.Master().ID(), Subject: "Renamed",
			Time: source.Master().Time(), Recurrence: source.Master().Recurrence(),
			OnlineMeeting: true, OnlineMeetingProvider: shared.Some(calendar.OnlineMeetingProviderTeamsForBusiness),
		}
		mutate(&input)
		master, err := calendar.NewSeriesMaster(input)
		if err != nil {
			t.Fatal(err)
		}
		return master
	}
	if !update.Confirms(build(func(*calendar.SeriesMasterInput) {})) {
		t.Error("a master with every requested value must confirm")
	}
	declined := build(func(i *calendar.SeriesMasterInput) {
		i.OnlineMeeting, i.OnlineMeetingProvider = false, shared.None[calendar.OnlineMeetingProvider]()
	})
	if update.Confirms(declined) || !update.ConfirmsWithoutOnlineMeeting(declined) {
		t.Error("a declined online meeting must confirm only without the meeting")
	}
	for name, mutate := range map[string]func(*calendar.SeriesMasterInput){
		"other subject": func(i *calendar.SeriesMasterInput) { i.Subject = "Other" },
		"other id":      func(i *calendar.SeriesMasterInput) { i.ID = eventID(t, "other-master") },
		"other view":    func(i *calendar.SeriesMasterInput) { i.Reference = viewForAccount(t, "other-account") },
		"other time":    func(i *calendar.SeriesMasterInput) { i.Time = mustTimed(t, timestamp(10), timestamp(11)) },
		"other recurrence": func(i *calendar.SeriesMasterInput) {
			i.Recurrence = weeklyRecurrence(t, date(t, 2030, time.January, 15), "UTC")
		},
	} {
		other := build(mutate)
		if update.Confirms(other) || update.ConfirmsWithoutOnlineMeeting(other) {
			t.Errorf("%s must not confirm", name)
		}
	}
	// Only a declined meeting may be dropped: a change that turns no meeting on must not use the fallback.
	plain, _ := calendar.NewSeriesMasterUpdate(source, scheduleDraft(t, "Renamed", timestamp(9), timestamp(10), source.Master().Recurrence()))
	if plain.ConfirmsWithoutOnlineMeeting(declined) {
		t.Error("an update that requested no meeting must not use the declined-meeting fallback")
	}
}

func TestSeriesEditValuesHideTheirContentsInFormatting(t *testing.T) {
	t.Parallel()
	source := versionedMaster(t, "UTC")
	draft := scheduleDraft(t, "Secret subject", timestamp(9), timestamp(10), source.Master().Recurrence())
	update, err := calendar.NewSeriesMasterUpdate(source, draft)
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []any{source.Master(), source, draft, update} {
		redacttest.AssertHides(t, value, "Standup", "Secret subject", "synthetic-master", "synthetic-account", "version-1", "2030")
	}
}

func TestSeriesMasterUpdateConfirmsAWindowsZoneButDetectsChangesExactly(t *testing.T) {
	t.Parallel()
	source := versionedMaster(t, "Europe/Berlin")
	windows := weeklyRecurrence(t, date(t, 2030, time.January, 8), "W. Europe Standard Time")
	draft, err := calendar.NewTimedSeriesMasterUpdateDraft(calendar.TimedSeriesMasterUpdateInput{
		Subject:    "Standup",
		LocalStart: local(t, 2030, time.January, 8, 9, 0),
		LocalEnd:   local(t, 2030, time.January, 8, 10, 0),
		TimeZone:   "W. Europe Standard Time",
		Start:      timestamp(9),
		End:        timestamp(10),
		Recurrence: windows,
	})
	if err != nil {
		t.Fatal(err)
	}
	update, err := calendar.NewSeriesMasterUpdate(source, draft)
	if err != nil {
		t.Fatalf("writing the zone another way is a change: error = %v", err)
	}
	if !update.ChangesSchedule() {
		t.Error("a recurrence written in another zone name changes the schedule")
	}
	echoed := calendar.NewVersionedSeriesMaster(seriesMaster(t, "Standup", "W. Europe Standard Time"), version(t, "version-2"))
	if !update.Confirms(echoed.Master()) {
		t.Error("the Windows zone name Graph stores for the draft's zone must confirm")
	}
	other := calendar.NewVersionedSeriesMaster(seriesMaster(t, "Standup", "Eastern Standard Time"), version(t, "version-2"))
	if update.Confirms(other.Master()) {
		t.Error("another zone must not confirm")
	}

	// A draft written in the IANA name is confirmed by the Windows name Graph echoes.
	berlinDraft, err := calendar.NewTimedSeriesMasterUpdateDraft(calendar.TimedSeriesMasterUpdateInput{
		Subject:    "Renamed",
		LocalStart: local(t, 2030, time.January, 8, 9, 0),
		LocalEnd:   local(t, 2030, time.January, 8, 10, 0),
		TimeZone:   "Europe/Berlin",
		Start:      timestamp(9),
		End:        timestamp(10),
		Recurrence: weeklyRecurrence(t, date(t, 2030, time.January, 8), "Europe/Berlin"),
	})
	if err != nil {
		t.Fatal(err)
	}
	renamed, err := calendar.NewSeriesMasterUpdate(calendar.NewVersionedSeriesMaster(seriesMaster(t, "Standup", "Europe/Berlin"), version(t, "version-1")), berlinDraft)
	if err != nil {
		t.Fatal(err)
	}
	if !renamed.Confirms(seriesMaster(t, "Renamed", "W. Europe Standard Time")) {
		t.Error("the Windows name of the draft's zone must confirm")
	}
	if renamed.Confirms(seriesMaster(t, "Renamed", "Eastern Standard Time")) {
		t.Error("another zone must not confirm")
	}
}

func TestTimedSeriesMasterUpdateDraftAcceptsAnyUsableZoneName(t *testing.T) {
	t.Parallel()
	for zone, want := range map[string]bool{
		"UTC": true, "Europe/Berlin": true, "W. Europe Standard Time": true, "Local": false,
	} {
		_, err := calendar.NewTimedSeriesMasterUpdateDraft(calendar.TimedSeriesMasterUpdateInput{
			Subject:    "Standup",
			LocalStart: local(t, 2030, time.January, 8, 9, 0),
			LocalEnd:   local(t, 2030, time.January, 8, 10, 0),
			TimeZone:   zone,
			Start:      timestamp(9),
			End:        timestamp(10),
			Recurrence: weeklyRecurrence(t, date(t, 2030, time.January, 8), zone),
		})
		if (err == nil) != want {
			t.Errorf("zone %q: error = %v, want accepted = %v", zone, err, want)
		}
	}
	// A draft whose zone differs from its recurrence's, or names no zone, is invalid.
	for _, zone := range []string{"", "Europe/Berlin"} {
		_, err := calendar.NewTimedSeriesMasterUpdateDraft(calendar.TimedSeriesMasterUpdateInput{
			Subject:    "Standup",
			LocalStart: local(t, 2030, time.January, 8, 9, 0),
			LocalEnd:   local(t, 2030, time.January, 8, 10, 0),
			TimeZone:   zone,
			Start:      timestamp(9),
			End:        timestamp(10),
			Recurrence: weeklyRecurrence(t, date(t, 2030, time.January, 8), "UTC"),
		})
		if err == nil {
			t.Errorf("zone %q against a UTC recurrence was accepted", zone)
		}
	}
}
