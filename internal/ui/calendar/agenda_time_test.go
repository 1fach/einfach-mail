package calendar

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/application/applicationtest"
	domainaccount "einfach-mail/internal/domain/account"
)

// naturalWidth is how wide text is when nothing cuts it.
func naturalWidth(t *testing.T, text string, scale float32) float32 {
	t.Helper()
	tt := newTester(t, func() {
		installTheme()
		ui.Row().Children(func() { ui.Text(text) })
	}, 1000, 200, ui.TesterOptions{Preferences: ui.Preferences{TextScale: scale}})
	r, ok := tt.Find(text)
	if !ok {
		t.Fatalf("%q is not drawn on its own", text)
	}
	return r.W
}

func TestAgendaTimesAreShownWholeAtLargerText(t *testing.T) {
	account := domainaccount.NewCapabilities(domainaccount.FullMailCapabilities(), domainaccount.FullCalendarCapabilities())
	for _, scale := range []float32{1, 1.5} {
		h := newHarnessSized(t, regionUS, account, 1600, 900,
			ui.TesterOptions{Preferences: ui.Preferences{TextScale: scale}}, func(h *harness) {
				noon := h.view.Range().Start().Add(11 * time.Hour)
				h.seedDelta(
					applicationtest.Occurrence(h.view, "crossing", "Crossing noon", noon, noon.Add(time.Hour)),
					applicationtest.Occurrence(h.view, "overnight", "Overnight", noon.Add(-time.Hour), noon.Add(24*time.Hour)),
				)
			})
		h.waitSynced()
		h.cal.SetLayout(LayoutAgenda)
		h.waitFor("agenda", func() bool { return h.tt.HasText("Crossing noon") })
		for _, label := range []string{"11:00 AM – 12:00 PM", "10:00 AM · continues"} {
			shown, ok := h.tt.Find(label)
			if !ok {
				t.Fatalf("%vx: no %q; texts=%q", scale, label, h.tt.Texts())
			}
			if whole := naturalWidth(t, label, scale); shown.W < whole-0.5 {
				t.Errorf("%vx: %q is cut to %vpx of %vpx", scale, label, shown.W, whole)
			}
		}
	}
}
