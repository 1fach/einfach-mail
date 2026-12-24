package theme

import (
	"fmt"
	"testing"
)

func TestCalendarColorsKeepTheirContrastForEveryToken(t *testing.T) {
	for name, p := range categoryPalettes() {
		t.Run(name, func(t *testing.T) {
			for token := -1; token <= CalendarColorCount; token++ {
				c := p.CalendarColors(token)
				label := fmt.Sprintf("token %d", token)
				onContent, onCard := c.Fill.Over(p.Content), c.Fill.Over(p.Card)
				assertContrast(t, label+" text on fill over content", c.Text, onContent, 4.5)
				assertContrast(t, label+" text on fill over card", c.Text, onCard, 4.5)
				assertContrast(t, label+" selected text on selected fill", c.SelectedText, c.SelectedFill, 4.5)
				assertContrast(t, label+" dot on navigation", c.Dot, p.Navigation, 3)
				assertContrast(t, label+" dot on content", c.Dot, p.Content, 3)
				assertContrast(t, label+" dot on card", c.Dot, p.Card, 3)
				assertContrast(t, label+" accent on fill over content", c.Accent, onContent, 3)
				assertContrast(t, label+" accent on fill over card", c.Accent, onCard, 3)
				assertContrast(t, label+" selected fill on content", c.SelectedFill, p.Content, 3)
				for field, alpha := range map[string]uint8{"fill": c.Fill.A, "border": c.Border.A, "dot": c.Dot.A, "text": c.Text.A} {
					if alpha == 0 {
						t.Errorf("%s: %s is fully transparent", label, field)
					}
				}
			}
		})
	}
}

func TestCalendarColorsFallBackToTheAccentOutsideTheTokens(t *testing.T) {
	for name, p := range categoryPalettes() {
		t.Run(name, func(t *testing.T) {
			none := p.CalendarColors(-1)
			if none.Dot != p.CalendarPrimary || none.SelectedFill != p.Primary || none.SelectedText != p.OnPrimary ||
				none.Fill != p.ListActive || none.Border != p.ControlBorder || none.Accent != p.CalendarPrimary || none.Text != p.Text {
				t.Fatalf("neutral token = %+v, want the palette accent", none)
			}
			for _, token := range []int{-1000, -2, CalendarColorCount, CalendarColorCount + 1, 1 << 30} {
				if got := p.CalendarColors(token); got != none {
					t.Errorf("token %d = %v, want the neutral colors %v", token, got, none)
				}
			}
			for token := 0; token < CalendarColorCount; token++ {
				if p.CalendarColors(token) == none {
					t.Errorf("token %d must not look like the automatic color", token)
				}
			}
		})
	}
}

func TestCalendarColorsAreDistinctPerToken(t *testing.T) {
	for name, p := range categoryPalettes() {
		t.Run(name, func(t *testing.T) {
			seen := map[string]int{}
			for token := -1; token < CalendarColorCount; token++ {
				key := fmt.Sprint(p.CalendarColors(token).Dot)
				if other, dup := seen[key]; dup {
					t.Errorf("tokens %d and %d share the dot color", other, token)
				}
				seen[key] = token
			}
		})
	}
}

func TestCalendarColorCountMatchesTheDomainTokens(t *testing.T) {
	if CalendarColorCount != 9 {
		t.Fatalf("CalendarColorCount = %d, want 9", CalendarColorCount)
	}
}

// TestNeutralCalendarColorsStayVisibleOverTheSelectedRow guards the dark mode
// case: the primary accent falls under 3:1 over the selected row tint, so the
// neutral dot and stripe use the calendar accent.
func TestNeutralCalendarColorsStayVisibleOverTheSelectedRow(t *testing.T) {
	for name, p := range categoryPalettes() {
		t.Run(name, func(t *testing.T) {
			none := p.CalendarColors(-1)
			selectedRow := p.ListActive.Over(p.Content)
			assertContrast(t, "neutral dot over the selected row", none.Dot, selectedRow, 3)
			assertContrast(t, "neutral accent over the selected row", none.Accent, selectedRow, 3)
			assertContrast(t, "neutral selected fill on content", none.SelectedFill, p.Content, 3)
		})
	}
}

func TestCalendarRestFillAlphaMatchesTheDesign(t *testing.T) {
	for _, tc := range []struct {
		name string
		p    Palette
		want float32
	}{{"light", Light(), 0.14}, {"dark", Dark(), 0.20}} {
		t.Run(tc.name, func(t *testing.T) {
			got := float32(tc.p.CalendarColors(0).Fill.A) / 255
			if diff := got - tc.want; diff > 0.01 || diff < -0.01 {
				t.Errorf("fill alpha = %.3f, want %.2f", got, tc.want)
			}
		})
	}
}
