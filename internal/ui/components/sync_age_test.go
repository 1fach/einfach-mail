package components

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

var epoch = time.Date(2026, time.December, 3, 12, 0, 0, 0, time.UTC)

func TestRelativeAge(t *testing.T) {
	tests := []struct {
		name    string
		elapsed time.Duration
		want    string
	}{
		{name: "just now", elapsed: 0, want: "less than a minute ago"},
		{name: "under a minute", elapsed: 59 * time.Second, want: "less than a minute ago"},
		{name: "one minute", elapsed: time.Minute, want: "1 min ago"},
		{name: "minutes round down", elapsed: 5*time.Minute + 59*time.Second, want: "5 min ago"},
		{name: "last minute of the hour", elapsed: time.Hour - time.Second, want: "59 min ago"},
		{name: "one hour", elapsed: time.Hour, want: "1 hr ago"},
		{name: "hours round down", elapsed: 3*time.Hour + 59*time.Minute, want: "3 hr ago"},
		{name: "last hour of the day", elapsed: 24*time.Hour - time.Second, want: "23 hr ago"},
		{name: "one day", elapsed: 24 * time.Hour, want: "1 day ago"},
		{name: "almost two days", elapsed: 48*time.Hour - time.Second, want: "1 day ago"},
		{name: "two days", elapsed: 48 * time.Hour, want: "2 days ago"},
		{name: "many days", elapsed: 45 * 24 * time.Hour, want: "45 days ago"},
		{name: "a clock that moved back", elapsed: -3 * time.Hour, want: "less than a minute ago"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := RelativeAge(epoch, epoch.Add(-tc.elapsed)); got != tc.want {
				t.Errorf("RelativeAge(%v ago) = %q, want %q", tc.elapsed, got, tc.want)
			}
		})
	}
}

func TestRelativeAgeOfNoSyncIsNever(t *testing.T) {
	if got := RelativeAge(epoch, time.Time{}); got != "never" {
		t.Errorf("RelativeAge(zero) = %q, want never", got)
	}
}

func TestNextAgeChangeLandsOnTheNextLabelBoundary(t *testing.T) {
	tests := []struct {
		name    string
		elapsed time.Duration
		want    time.Duration
	}{
		{name: "fresh", elapsed: 0, want: time.Minute},
		{name: "mid first minute", elapsed: 20 * time.Second, want: 40 * time.Second},
		{name: "on a minute", elapsed: time.Minute, want: time.Minute},
		{name: "inside a minute", elapsed: 5*time.Minute + 10*time.Second, want: 50 * time.Second},
		{name: "last second of the hour", elapsed: time.Hour - time.Second, want: time.Second},
		{name: "inside an hour", elapsed: 3*time.Hour + 20*time.Minute, want: 40 * time.Minute},
		{name: "inside a day", elapsed: 24*time.Hour + 6*time.Hour, want: 18 * time.Hour},
		{name: "future timestamps are treated as fresh", elapsed: -time.Hour, want: time.Minute},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := nextAgeChange(epoch, epoch.Add(-tc.elapsed)); got != tc.want {
				t.Errorf("nextAgeChange = %v, want %v", got, tc.want)
			}
			// The label really does change at that moment and not before.
			last := epoch.Add(-tc.elapsed)
			before := RelativeAge(epoch.Add(nextAgeChange(epoch, last)-time.Nanosecond), last)
			after := RelativeAge(epoch.Add(nextAgeChange(epoch, last)), last)
			if tc.elapsed >= 0 && before == after {
				t.Errorf("label %q does not change at the boundary", after)
			}
		})
	}
}

func TestSyncAgeRefreshesItselfAsTheClockAdvances(t *testing.T) {
	last := epoch
	view := func() { SyncAge(Fixed(last)) }
	tt := newTester(t, view, 300, 100, ui.TesterOptions{Now: epoch})

	steps := []struct {
		name    string
		advance time.Duration
		want    string
	}{
		{name: "at the start", advance: 0, want: "less than a minute ago"},
		{name: "30 s", advance: 30 * time.Second, want: "less than a minute ago"},
		{name: "59 s", advance: 29 * time.Second, want: "less than a minute ago"},
		{name: "60 s", advance: time.Second, want: "1 min ago"},
		{name: "5 min", advance: 4 * time.Minute, want: "5 min ago"},
		{name: "59 min", advance: 54 * time.Minute, want: "59 min ago"},
		{name: "1 hr", advance: time.Minute, want: "1 hr ago"},
		{name: "23 hr", advance: 22 * time.Hour, want: "23 hr ago"},
		{name: "1 day", advance: time.Hour, want: "1 day ago"},
		{name: "3 days", advance: 2 * 24 * time.Hour, want: "3 days ago"},
	}
	for _, step := range steps {
		tt.Advance(step.advance)
		if !tt.HasText(step.want) {
			t.Fatalf("%s: texts %q, want %q", step.name, tt.Texts(), step.want)
		}
	}
}

func TestSyncAgeWithNoSyncShowsNeverAndNeedsNoTimer(t *testing.T) {
	view := func() { SyncAge(Fixed(time.Time{})) }
	tt := newTester(t, view, 300, 100, ui.TesterOptions{Now: epoch})
	if !tt.HasText("never") {
		t.Fatalf("texts %q", tt.Texts())
	}
	if tt.Timers() != 0 || tt.FrameRequested() {
		t.Error("a label that never changes should not keep asking for frames")
	}
	tt.Advance(48 * time.Hour)
	if !tt.HasText("never") {
		t.Errorf("texts %q after two days", tt.Texts())
	}
}

func TestSyncAgeFollowsANewSyncTime(t *testing.T) {
	last := ui.NewSignal(epoch.Add(-2 * time.Hour))
	view := func() { SyncAge(last.Get) }
	tt := newTester(t, view, 300, 100, ui.TesterOptions{Now: epoch})
	if !tt.HasText("2 hr ago") {
		t.Fatalf("texts %q", tt.Texts())
	}
	last.Set(tt.Now())
	tt.Frame()
	if !tt.HasText("less than a minute ago") {
		t.Errorf("texts %q after a sync", tt.Texts())
	}
}

func TestClocksStopWithTheirView(t *testing.T) {
	views := map[string]func(){
		"sync age": func() { SyncAge(Fixed(epoch)) },
		"clock": func() {
			clock := ClockOf(time.UTC)
			ui.Text(func() string { return clock().FormatInstant(epoch) })
		},
	}
	for name, view := range views {
		t.Run(name, func(t *testing.T) {
			show := ui.NewSignal(true)
			tt := newTester(t, func() { ui.Show(show, view) }, 300, 100, ui.TesterOptions{Now: epoch})
			if tt.Timers() != 1 {
				t.Fatalf("%d timers wait while the label shows, want 1", tt.Timers())
			}
			show.Set(false)
			tt.Frame()
			if tt.Timers() != 0 {
				t.Errorf("%d timers wait after the label went", tt.Timers())
			}
		})
	}
}

func TestSyncAgeKeepsOneTimerAsTheSyncTimeChanges(t *testing.T) {
	last := ui.NewSignal(time.Time{})
	tt := newTester(t, func() { SyncAge(last.Get) }, 300, 100, ui.TesterOptions{Now: epoch})
	for range 3 {
		last.Set(tt.Now())
		tt.Advance(10 * time.Second)
	}
	if tt.Timers() != 1 {
		t.Errorf("%d timers wait after three syncs, want 1", tt.Timers())
	}
	tt.Advance(50 * time.Second)
	if !tt.HasText("1 min ago") {
		t.Errorf("texts %q a minute after the last sync", tt.Texts())
	}
}
