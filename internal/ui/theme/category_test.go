package theme

import (
	"fmt"
	"testing"
)

func categoryPalettes() map[string]Palette {
	return map[string]Palette{"light": Light(), "dark": Dark()}
}

func TestCategoryColorsKeepTheirContrastForEveryPreset(t *testing.T) {
	for name, p := range categoryPalettes() {
		t.Run(name, func(t *testing.T) {
			for preset := -1; preset <= CategoryPresetCount; preset++ {
				c := p.CategoryColors(preset)
				label := fmt.Sprintf("preset %d", preset)
				content, card := c.Fill.Over(p.Content), c.Fill.Over(p.Card)
				assertContrast(t, label+" text on fill over content", c.Text, content, 4.5)
				assertContrast(t, label+" text on fill over card", c.Text, card, 4.5)
				assertContrast(t, label+" dot on fill over content", c.Dot, content, 3)
				assertContrast(t, label+" dot on fill over card", c.Dot, card, 3)
				for field, color := range map[string]uint8{"fill": c.Fill.A, "text": c.Text.A, "border": c.Border.A, "dot": c.Dot.A} {
					if color == 0 {
						t.Errorf("%s: %s is fully transparent", label, field)
					}
				}
			}
		})
	}
}

func TestCategoryColorsFallBackToNeutralOutsideThePresets(t *testing.T) {
	for name, p := range categoryPalettes() {
		t.Run(name, func(t *testing.T) {
			none := p.CategoryColors(-1)
			for _, preset := range []int{-1000, -2, CategoryPresetCount, CategoryPresetCount + 1, 1 << 30} {
				if got := p.CategoryColors(preset); got != none {
					t.Errorf("preset %d = %v, want the neutral colors %v", preset, got, none)
				}
			}
			for preset := 0; preset < CategoryPresetCount; preset++ {
				if p.CategoryColors(preset) == none {
					t.Errorf("preset %d must not look like no color", preset)
				}
			}
		})
	}
}

func TestCategoryPresetCountMatchesGraph(t *testing.T) {
	if CategoryPresetCount != 25 {
		t.Fatalf("CategoryPresetCount = %d, want 25", CategoryPresetCount)
	}
}

func TestCategoryColorsAreDistinctPerPreset(t *testing.T) {
	for name, p := range categoryPalettes() {
		t.Run(name, func(t *testing.T) {
			seen := map[string]int{}
			for preset := 0; preset < CategoryPresetCount; preset++ {
				key := fmt.Sprint(p.CategoryColors(preset).Dot)
				if other, dup := seen[key]; dup {
					t.Errorf("presets %d and %d share the dot color", other, preset)
				}
				seen[key] = preset
			}
		})
	}
}

func TestCategoryFillAlphaMatchesTheDesign(t *testing.T) {
	for _, tc := range []struct {
		name string
		p    Palette
		want float32
	}{{"light", Light(), 0.14}, {"dark", Dark(), 0.20}} {
		t.Run(tc.name, func(t *testing.T) {
			got := float32(tc.p.CategoryColors(7).Fill.A) / 255
			if diff := got - tc.want; diff > 0.01 || diff < -0.01 {
				t.Errorf("fill alpha = %.3f, want %.2f", got, tc.want)
			}
		})
	}
}
