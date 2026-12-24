package calendar

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	domainaccount "einfach-mail/internal/domain/account"
	domaincalendar "einfach-mail/internal/domain/calendar"
	"einfach-mail/internal/ui/theme"
)

func TestMiniMonthShowsThePeriodAsOneStripAndTodayAsADisc(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
	h.waitSynced()
	p := theme.Light()

	thursday := h.mustHave(ui.RoleButton, "Thursday, January 10, 2030, in the shown week").Bounds
	friday := h.mustHave(ui.RoleButton, "Friday, January 11, 2030, in the shown week").Bounds
	middle := thursday.Y + 3 // above the digits
	strip := h.pixelAt(thursday.X+thursday.W/2, middle)
	if near(strip, p.Navigation) {
		t.Fatalf("a day of the shown week has no strip behind it: %v", strip)
	}
	if seam := h.pixelAt((thursday.X+thursday.W+friday.X)/2, middle); !near(seam, s.Color{R: strip.R, G: strip.G, B: strip.B, A: 255}) {
		t.Errorf("the strip breaks between two days of the week: %v beside %v", seam, strip)
	}

	today := h.mustHave(ui.RoleButton, "Wednesday, January 9, 2030, today, in the shown week").Bounds
	h.requirePixel("today's disc", today.X+today.W/2, today.Y+3, p.Primary)
	outside := h.mustHave(ui.RoleButton, "Monday, January 14, 2030").Bounds
	if h.hasPixel(outside, p.ListActive.Over(p.Navigation)) {
		t.Error("a day outside the shown week sits on the strip")
	}
}

func TestMiniMonthHeaderHasItsTitleOnTheLeftAndTwoSmallButtonsOnTheRight(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
	h.waitSynced()

	title, ok := h.tt.Find("January 2030")
	if !ok {
		t.Fatalf("no month title; texts=%q", h.tt.Texts())
	}
	previous, next := h.mustHave(ui.RoleButton, "Previous month").Bounds, h.mustHave(ui.RoleButton, "Next month").Bounds
	if title.X+title.W > previous.X || previous.X+previous.W > next.X {
		t.Errorf("the header is not title %+v, previous %+v, next %+v from the left", title, previous, next)
	}
	for name, b := range map[string]ui.Rect{"previous": previous, "next": next} {
		if b.W > 32 || b.H > 32 {
			t.Errorf("the %s button is %v by %v, want a small ghost button", name, b.W, b.H)
		}
	}
}

func TestShownCalendarSwatchesAreFilledWithATickAndHiddenOnesAreHollow(t *testing.T) {
	h := newMultiCalendarHarness(t, map[string]bool{teamCalendarID: false})
	h.waitSynced()
	p := theme.Light()
	// inside counts the pixels of the swatch's inner square, away from its rim.
	inside := func(name string, of s.Color) (n int) {
		b := h.mustHave(ui.RoleCheckBox, name).Bounds
		cx, cy := b.X+theme.SpaceS+calendarSwatchSize/2, b.Y+b.H/2
		for dy := float32(-4); dy <= 4; dy++ {
			for dx := float32(-4); dx <= 4; dx++ {
				if near(h.pixelAt(cx+dx, cy+dy), of) {
					n++
				}
			}
		}
		return n
	}
	main := p.CalendarColors(domaincalendar.CalendarColorLightBlue.ThemeIndex())
	if inside("Show Calendar, your calendar", main.Dot) == 0 || inside("Show Calendar, your calendar", p.Card) == 0 {
		t.Error("a shown calendar's swatch is not a filled square with a tick")
	}
	team := p.CalendarColors(domaincalendar.CalendarColorLightGreen.ThemeIndex())
	if inside("Show Team Releases", team.Dot) != 0 {
		t.Error("a hidden calendar's swatch is filled inside its rim")
	}
}

func TestMiniMonthDaysOfOtherMonthsStayReadable(t *testing.T) {
	for name, p := range map[string]theme.Palette{"light": theme.Light(), "dark": theme.Dark()} {
		digits := outsideMonthDay(p)
		for place, background := range map[string]s.Color{
			"the sidebar": p.Navigation,
			"the strip":   p.ListActive.Over(p.Navigation),
		} {
			if got := theme.ContrastRatio(digits, background); got < 4.5 {
				t.Errorf("%s: days of other months have %.2f:1 on %s, want 4.5:1", name, got, place)
			}
		}
	}
}
