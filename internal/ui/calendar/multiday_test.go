package calendar

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/application/applicationtest"
	appcalendar "einfach-mail/internal/application/calendar"
	domainaccount "einfach-mail/internal/domain/account"
	domaincalendar "einfach-mail/internal/domain/calendar"
	domainshared "einfach-mail/internal/domain/shared"
)

func TestTimedEventOfADayOrMoreIsAnAllDayChipOnEveryDayItCovers(t *testing.T) {
	newYork := mustZone(t, "America/New_York")
	tests := []struct {
		name       string
		zone       *time.Location
		weekOf     time.Time
		start, end time.Time
		days       []int
		wantAllDay bool
	}{
		{
			name: "three days", zone: time.UTC, weekOf: time.Date(2030, 1, 7, 0, 0, 0, 0, time.UTC),
			start: time.Date(2030, 1, 7, 9, 0, 0, 0, time.UTC), end: time.Date(2030, 1, 9, 17, 0, 0, 0, time.UTC),
			days: []int{0, 1, 2}, wantAllDay: true,
		},
		{
			name: "exactly 24 hours", zone: time.UTC, weekOf: time.Date(2030, 1, 7, 0, 0, 0, 0, time.UTC),
			start: time.Date(2030, 1, 7, 9, 0, 0, 0, time.UTC), end: time.Date(2030, 1, 8, 9, 0, 0, 0, time.UTC),
			days: []int{0, 1}, wantAllDay: true,
		},
		{
			name: "23 hours across midnight", zone: time.UTC, weekOf: time.Date(2030, 1, 7, 0, 0, 0, 0, time.UTC),
			start: time.Date(2030, 1, 7, 23, 0, 0, 0, time.UTC), end: time.Date(2030, 1, 8, 22, 0, 0, 0, time.UTC),
			days: []int{0, 1}, wantAllDay: false,
		},
		{
			// 23 hours elapsed, one calendar day on the wall clock.
			name: "spring forward keeps a wall-clock day", zone: newYork, weekOf: time.Date(2030, 3, 4, 0, 0, 0, 0, time.UTC),
			start: time.Date(2030, 3, 9, 12, 0, 0, 0, newYork), end: time.Date(2030, 3, 10, 12, 0, 0, 0, newYork),
			days: []int{5, 6}, wantAllDay: true,
		},
		{
			// 24.5 hours elapsed, under one calendar day on the wall clock.
			name: "fall back shorter than a wall-clock day", zone: newYork, weekOf: time.Date(2030, 10, 28, 0, 0, 0, 0, time.UTC),
			start: time.Date(2030, 11, 2, 12, 0, 0, 0, newYork), end: time.Date(2030, 11, 3, 11, 30, 0, 0, newYork),
			days: []int{5, 6}, wantAllDay: false,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			week := periodForZone(PeriodWeek, applicationtest.AccountID("calendar"), date(tc.weekOf.Year(), tc.weekOf.Month(), tc.weekOf.Day()), tc.zone, time.Monday)
			event := applicationtest.Occurrence(week.View(), "multi", "Synthetic offsite", tc.start.UTC(), tc.end.UTC())
			agenda := buildPeriodAgenda([]domaincalendar.Occurrence{event}, week, date(2030, time.January, 1), 24)
			covered := 0
			for i, day := range agenda.days {
				events := agenda.dayEvents(day)
				if !slicesContains(tc.days, i) {
					if len(events) != 0 {
						t.Fatalf("day %d shows %d events, want none", i, len(events))
					}
					continue
				}
				covered++
				if len(events) != 1 {
					t.Fatalf("day %d shows %d events, want 1", i, len(events))
				}
				if got := events[0].span.allDay; got != tc.wantAllDay {
					t.Errorf("day %d span.allDay = %v, want %v", i, got, tc.wantAllDay)
				}
				if got := agenda.time.placements[day.start].allDay; got != tc.wantAllDay {
					t.Errorf("day %d placement.allDay = %v, want %v", i, got, tc.wantAllDay)
				}
			}
			wantRows := 0
			if tc.wantAllDay {
				wantRows = 1
			}
			if agenda.time.allDayRows != wantRows {
				t.Errorf("allDayRows = %d, want %d", agenda.time.allDayRows, wantRows)
			}
			if covered != len(tc.days) {
				t.Errorf("covered %d days, want %d", covered, len(tc.days))
			}
		})
	}
}

func slicesContains(list []int, v int) bool {
	for _, item := range list {
		if item == v {
			return true
		}
	}
	return false
}

func TestAllDayChipsLeadTheDayInDrawnOrder(t *testing.T) {
	week := periodForZone(PeriodWeek, applicationtest.AccountID("calendar"), date(2030, time.January, 7), time.UTC, time.Monday)
	view := week.View()
	start := view.Range().Start()
	standup := applicationtest.Occurrence(view, "standup", "Standup", start.Add(8*time.Hour), start.Add(9*time.Hour))
	offsite := applicationtest.Occurrence(view, "offsite", "Offsite", start.Add(9*time.Hour), start.Add(57*time.Hour))
	holiday := allDayOccurrence(t, view, "holiday", "Holiday", start, start.Add(24*time.Hour))
	agenda := buildPeriodAgenda([]domaincalendar.Occurrence{standup, offsite, holiday}, week, date(2030, time.January, 1), 24)

	monday := agenda.dayEvents(agenda.days[0])
	var got []string
	for _, event := range monday {
		got = append(got, eventSubject(event.event))
	}
	if strings.Join(got, ",") != "Holiday,Offsite,Standup" {
		t.Fatalf("Monday order = %v, want all-day chips before the hours", got)
	}
	first := agenda.days[0].start
	for i, want := range []placement{{allDay: true, allDayRow: 0}, {allDay: true, allDayRow: 1}} {
		if agenda.time.placements[first+i] != want {
			t.Errorf("placement %d = %+v, want %+v", i, agenda.time.placements[first+i], want)
		}
	}
	if agenda.time.placements[first+2].allDay {
		t.Errorf("standup placement = %+v, want the hours", agenda.time.placements[first+2])
	}
}

func allDayOccurrence(t *testing.T, view domaincalendar.ViewReference, id, subject string, start, end time.Time) domaincalendar.Occurrence {
	t.Helper()
	var timePatch domaincalendar.OccurrenceTimePatch
	timePatch.SetStart(start)
	timePatch.SetEnd(end)
	timePatch.SetIsAllDay(true)
	var patch domaincalendar.OccurrencePatch
	patch.SetSubject(domainshared.Some(subject))
	patch.SetTime(timePatch)
	return applicationtest.Must(patch.NewOccurrence(view, applicationtest.Must(domainshared.NewEventID(id))))
}

func TestGridDrawsMultiDayTimedEventInAllDayRowAndOvernightInHours(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		start := h.view.Range().Start()
		offsite := applicationtest.Occurrence(h.view, "offsite", "Synthetic offsite", start.Add(9*time.Hour), start.Add(65*time.Hour))
		overnight := applicationtest.Occurrence(h.view, "overnight", "Synthetic overnight", start.Add(5*24*time.Hour+7*time.Hour), start.Add(6*24*time.Hour+6*time.Hour))
		h.provider.Strategy = appcalendar.SyncBySnapshot
		h.provider.Snapshot = func(domaincalendar.ViewReference) (appcalendar.SnapshotResponse, error) {
			return appcalendar.SnapshotResponse{Occurrences: []domaincalendar.Occurrence{offsite, overnight}}, nil
		}
	})
	h.waitSynced()

	heights := map[string][]float32{}
	for _, info := range h.tt.AccessAll() {
		if info.Role != ui.RoleButton {
			continue
		}
		for _, subject := range []string{"Synthetic offsite", "Synthetic overnight"} {
			if strings.HasSuffix(info.Name, ", "+subject) {
				heights[subject] = append(heights[subject], info.Bounds.H)
			}
		}
	}
	if got := heights["Synthetic offsite"]; len(got) != 3 {
		t.Fatalf("offsite cards = %v, want one per covered day", got)
	}
	for _, height := range heights["Synthetic offsite"] {
		if height > allDayChipHeight {
			t.Errorf("offsite card height %v, want an all-day chip of at most %v", height, allDayChipHeight)
		}
	}
	if got := heights["Synthetic overnight"]; len(got) != 2 {
		t.Fatalf("overnight cards = %v, want two", got)
	}
	for _, height := range heights["Synthetic overnight"] {
		if height <= allDayChipHeight {
			t.Errorf("overnight card height %v, want a block in the hours", height)
		}
	}
	h.mustHave(ui.RoleButton, "Tuesday, January 8, Jan 7 09:00 UTC–Jan 9 17:00 UTC, Synthetic offsite")
}

// A week with nothing cached shows an empty grid while the first sync runs.
// The hours open on the working day only once the events are known, so a
// block before it that the sync brings in is still in view.
func TestHoursOpenAtTheSyncedEventsNotTheEmptyCache(t *testing.T) {
	syncGate := make(chan struct{})
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		start := h.view.Range().Start()
		earlyBird := applicationtest.Occurrence(h.view, "early", "Synthetic early bird", start.Add(time.Hour), start.Add(2*time.Hour))
		h.provider.Strategy = appcalendar.SyncBySnapshot
		h.provider.Snapshot = func(domaincalendar.ViewReference) (appcalendar.SnapshotResponse, error) {
			<-syncGate
			return appcalendar.SnapshotResponse{Occurrences: []domaincalendar.Occurrence{earlyBird}}, nil
		}
	})
	h.waitFor("sync to start on an empty cache", func() bool { return h.cal.status == statusSyncing })
	h.tt.Frame()
	close(syncGate)
	h.waitSynced()

	card := h.mustHave(ui.RoleButton, "Monday, January 7, 01:00 UTC–02:00 UTC, Synthetic early bird")
	if card.Bounds.H <= 0 {
		t.Fatalf("early event is scrolled out of sight: bounds %+v", card.Bounds)
	}
}
