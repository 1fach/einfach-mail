package calendar

import (
	"image"
	"image/color"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	appcalendar "einfach-mail/internal/application/calendar"
	domainaccount "einfach-mail/internal/domain/account"
	domaincalendar "einfach-mail/internal/domain/calendar"
	"einfach-mail/internal/ui/theme"
)

// pixelAt relies on the Tester drawing one pixel per DIP. Image draws the whole
// frame, so a check that reads many pixels takes one image and uses pixelOf.
func (h *harness) pixelAt(x, y float32) color.RGBA {
	return pixelOf(h.tt.Image(), x, y)
}

func pixelOf(img *image.RGBA, x, y float32) color.RGBA {
	return img.RGBAAt(int(x), int(y))
}

func near(got color.RGBA, want s.Color) bool {
	diff := func(a, b uint8) int { return max(int(a)-int(b), int(b)-int(a)) }
	return diff(got.R, want.R) <= 3 && diff(got.G, want.G) <= 3 && diff(got.B, want.B) <= 3
}

func (h *harness) requirePixel(what string, x, y float32, want s.Color) {
	h.t.Helper()
	if got := h.pixelAt(x, y); !near(got, want) {
		h.t.Errorf("%s at (%.0f, %.0f) = %v, want about %v", what, x, y, got, color.RGBA{R: want.R, G: want.G, B: want.B, A: 255})
	}
}

func (h *harness) hasPixel(row ui.Rect, want s.Color) bool {
	img := h.tt.Image()
	for x := row.X; x < row.X+row.W; x++ {
		if near(pixelOf(img, x, row.Y+row.H/2), want) {
			return true
		}
	}
	return false
}

func TestEventBarsPaintTheirCalendarsColors(t *testing.T) {
	h := newMultiCalendarHarness(t, nil)
	h.waitSynced()
	p := theme.Light()
	bars := []struct {
		name  string
		color domaincalendar.CalendarColor
		today bool
	}{
		{"Monday, January 7, 09:00 UTC–10:00 UTC, Synthetic standup, Calendar", domaincalendar.CalendarColorLightBlue, false},
		{"Tuesday, January 8, 09:00 UTC–10:00 UTC, Synthetic release, Team Releases", domaincalendar.CalendarColorLightGreen, false},
		{"Wednesday, January 9, 09:00 UTC–10:00 UTC, Synthetic holiday, Company Holidays", domaincalendar.CalendarColorLightOrange, true},
	}
	for _, bar := range bars {
		colors := p.CalendarColors(bar.color.ThemeIndex())
		b := h.mustHave(ui.RoleButton, bar.name).Bounds
		midY := b.Y + b.H/2
		h.requirePixel(bar.name+" stripe", b.X+2, midY, colors.Accent)
		if corner := h.pixelAt(b.X+1, b.Y+1); near(corner, colors.Accent) {
			t.Errorf("%s: the stripe has a square corner, got %v", bar.name, corner)
		}
		// The wash lies over the column's own background, which is beside the bar.
		column := p.Content
		if bar.today {
			column = p.Primary.Alpha(todayTint).Over(p.Content)
		}
		h.requirePixel(bar.name+" fill", b.X+b.W-4, midY, colors.Fill.Over(column))
	}

	h.click(bars[1].name)
	colors := p.CalendarColors(domaincalendar.CalendarColorLightGreen.ThemeIndex())
	b := h.mustHave(ui.RoleButton, bars[1].name).Bounds
	midY := b.Y + b.H/2
	h.requirePixel("selected keeps the soft fill", b.X+b.W-4, midY, colors.Fill.Over(p.Content))
	h.requirePixel("selected stripe", b.X+2, midY, colors.Accent)
	h.requirePixel("selected outline", b.X+b.W-1, midY, colors.Accent)
}

func TestCalendarSwatchesAreSolidWhenShownAndHollowWhenHidden(t *testing.T) {
	h := newMultiCalendarHarness(t, map[string]bool{teamCalendarID: false})
	h.waitSynced()
	p := theme.Light()
	team := p.CalendarColors(domaincalendar.CalendarColorLightGreen.ThemeIndex())
	main := p.CalendarColors(domaincalendar.CalendarColorLightBlue.ThemeIndex())
	center := func(name string) (float32, float32) {
		b := h.mustHave(ui.RoleCheckBox, name).Bounds
		return b.X + 2 + calendarSwatchSize/2, b.Y + b.H/2
	}
	x, y := center("Show Team Releases")
	h.requirePixel("hidden calendar's swatch", x, y, p.Card)
	x, y = center("Show Calendar, your calendar")
	h.requirePixel("shown calendar's swatch", x, y, main.Dot)
	_ = team
}

func newTeamOverflowHarness(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		h.seedCalendars(nil, nil)
		h.provider.Calendars = h.provider.Calendars[:2]
		h.cache.SeedCalendars(h.provider.Calendars...)
		start := h.view.Range().Start().Add(24 * time.Hour)
		h.provider.Strategy = appcalendar.SyncBySnapshot
		h.provider.Snapshot = func(view domaincalendar.ViewReference) (appcalendar.SnapshotResponse, error) {
			if _, secondary := view.CalendarID().Get(); !secondary {
				return appcalendar.SnapshotResponse{}, nil
			}
			var events []domaincalendar.Occurrence
			for _, subject := range append(append([]string{}, tuesdayShown...), tuesdayHidden...) {
				events = append(events, allDayOccurrence(t, view, subject, subject, start, start.Add(24*time.Hour)))
			}
			return appcalendar.SnapshotResponse{Occurrences: events}, nil
		}
	})
	h.waitSynced()
	return h
}

func TestOverflowRowsOutlineTheSelectedEventInItsCalendarsColor(t *testing.T) {
	h := newTeamOverflowHarness(t)
	p := theme.Light()
	team := p.CalendarColors(domaincalendar.CalendarColorLightGreen.ThemeIndex())
	row := tuesdayAll + tuesdayHidden[0] + ", Team Releases"

	h.clickButton(tuesdayMore)
	h.clickButton(row)
	h.mustHave(ui.RoleRegion, "Event details")
	h.clickButton(tuesdayMore + ", including the selected event")
	b := h.mustHave(ui.RoleButton, row).Bounds
	midY := b.Y + b.H/2
	h.requirePixel("selected row outline", b.X+b.W-1, midY, team.Accent)
	if !h.hasPixel(b, team.Dot) {
		t.Error("the selected row has no dot in its calendar's color")
	}
	other := h.mustHave(ui.RoleButton, tuesdayAll+tuesdayHidden[1]+", Team Releases").Bounds
	if !h.hasPixel(other, team.Dot) {
		t.Error("an unselected row has no dot in its calendar's color")
	}
	if near(h.pixelAt(other.X+other.W-1, other.Y+other.H/2), team.Accent) {
		t.Error("an unselected row is outlined like the selected one")
	}
}
