package main

import (
	"fmt"
	"testing"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/workspace"
)

// The desktop's text size setting reaches the app as ui.Preferences.TextScale
// (GNOME's text-scaling-factor, Windows's Text size). These tests run the
// real Mail, Calendar and Settings views from the synthetic preview under it.

// textScales are the larger text sizes the layout must hold at.
var textScales = []float32{1.25, 1.5}

// windowSize is a window the screens are laid out in.
type windowSize struct {
	name          string
	width, height int
}

var textScaleWindows = []windowSize{
	{"1280x800", 1280, 800},
	{"compact", 640, 720},
}

// textScreen is a screen of the app: where it starts and what to click to
// reach it.
type textScreen struct {
	name     string
	scenario workspace.PreviewScenario
	dest     workspace.Destination
	clicks   []string
	ready    string
}

var textScreens = []textScreen{
	{"mail-list", workspace.PreviewFullAccess, workspace.DestinationMail, nil, "Q4 release checklist"},
	{"mail-reader", workspace.PreviewFullAccess, workspace.DestinationMail, []string{"Q4 release checklist"}, "Load HTML"},
	{"mail-composer", workspace.PreviewFullAccess, workspace.DestinationMail, []string{"New mail"}, "New message"},
	{"calendar-grid", workspace.PreviewFullAccess, workspace.DestinationCalendar, nil, "Weekly Team Standup"},
	{"calendar-all-day-overflow", workspace.PreviewFullAccess, workspace.DestinationCalendar, []string{"+3 more"}, "Partner Offsite"},
	{"calendar-agenda", workspace.PreviewFullAccess, workspace.DestinationCalendar, []string{"Agenda"}, "Design Review"},
	{"calendar-composer", workspace.PreviewFullAccess, workspace.DestinationCalendar, []string{"New event…"}, "New calendar event"},
	{"accounts", workspace.PreviewFullAccess, workspace.DestinationSettings, nil, "Einfach Mail Preview"},
	{"account-setup", workspace.PreviewExchangeForm, workspace.DestinationSettings, nil, "Discover endpoint"},
	{"appearance", workspace.PreviewFullAccess, workspace.DestinationSettings, []string{"Appearance"}, "Dark"},
	{"experimental", workspace.PreviewFullAccess, workspace.DestinationSettings, []string{"Experimental"}, "Translucent navigation pane"},
}

// openTextScreen lays the screen out in a window of size under the desktop's
// text scale, as the app starts under it.
func openTextScreen(t *testing.T, s textScreen, size windowSize, scale float32) *ui.Tester {
	t.Helper()
	ws := buildPreviewWorkspace(previewConfig{
		Enabled:            true,
		Scenario:           s.scenario,
		InitialDestination: s.dest,
	}, nil, &previewHTMLRenderer{})
	tt := ui.NewTesterWith(ws.Build, size.width, size.height, ui.TesterOptions{
		Preferences: ui.Preferences{TextScale: scale},
	})
	driveTextScreen(t, tt, s)
	return tt
}

func driveTextScreen(t *testing.T, tt *ui.Tester, s textScreen) {
	t.Helper()
	for _, click := range s.clicks {
		// The compact layout keeps the navigation actions in the drawer.
		if _, ok := tt.Find(click); !ok && tt.HasText("Open navigation") {
			if err := tt.Click("Open navigation"); err != nil {
				t.Fatalf("%s: open the navigation drawer: %v", s.name, err)
			}
		}
		waitUntil(t, tt, func() bool { _, ok := tt.Find(click); return ok }, "control "+click)
		if err := tt.Click(click); err != nil {
			t.Fatalf("%s: click %q: %v", s.name, click, err)
		}
	}
	waitUntil(t, tt, func() bool { return tt.HasText(s.ready) }, s.name+" ready: "+s.ready)
}

// textHeight returns the height of the box of text, and whether it is drawn.
func textHeight(tt *ui.Tester, text string) (float32, bool) {
	r, ok := tt.Find(text)
	return r.H, ok && r.H > 0
}

func TestTextScaleEnlargesBodyAndCaptionText(t *testing.T) {
	mail := textScreens[0]
	// A body text and two caption texts of the message list: the subject, its
	// preview line, and the day header.
	texts := []string{"Q4 release checklist", "Please review the pure-Go Linux build checklist before Friday.", "Today"}
	base := openTextScreen(t, mail, textScaleWindows[0], 1)
	for _, scale := range textScales {
		tt := openTextScreen(t, mail, textScaleWindows[0], scale)
		for _, text := range texts {
			want, ok := textHeight(base, text)
			if !ok {
				t.Fatalf("%q is not drawn at the usual size", text)
			}
			got, ok := textHeight(tt, text)
			if !ok {
				t.Fatalf("%q is not drawn at %vx", text, scale)
			}
			if got < want*scale*0.95 {
				t.Errorf("%q is %vpx tall at %vx text, want at least %vpx (%vpx at the usual size)",
					text, got, scale, want*scale*0.95, want)
			}
		}
	}
}

func TestTextScaleFollowsTheDesktopWhileTheAppRuns(t *testing.T) {
	mail := textScreens[0]
	ws := buildPreviewWorkspace(previewConfig{
		Enabled:            true,
		Scenario:           mail.scenario,
		InitialDestination: mail.dest,
	}, nil, &previewHTMLRenderer{})
	tt := ui.NewTester(ws.Build, 1280, 800)
	driveTextScreen(t, tt, mail)
	usual, _ := textHeight(tt, "Q4 release checklist")

	tt.SetPreferences(ui.Preferences{TextScale: 1.5})
	large, _ := textHeight(tt, "Q4 release checklist")
	if large < usual*1.5*0.95 {
		t.Errorf("subject is %vpx tall after the desktop moved to 1.5x, want at least %vpx", large, usual*1.5*0.95)
	}

	tt.SetPreferences(ui.Preferences{TextScale: 1})
	back, _ := textHeight(tt, "Q4 release checklist")
	if back != usual {
		t.Errorf("subject is %vpx tall after the desktop moved back to 1x, want %vpx", back, usual)
	}
}

func TestTextScaleKeepsEveryScreenReadable(t *testing.T) {
	for _, s := range textScreens {
		for _, size := range textScaleWindows {
			base := openTextScreen(t, s, size, 1)
			for _, scale := range textScales {
				t.Run(fmt.Sprintf("%s/%s/%vx", s.name, size.name, scale), func(t *testing.T) {
					tt := openTextScreen(t, s, size, scale)
					checkTextGrew(t, base, tt, scale)
					checkNoTextOverlap(t, base, tt)
				})
			}
		}
	}
}

// lineTextMaxHeight is the tallest a single line of text is at the usual size,
// a subtitle with its line height. Taller boxes are controls, avatars and
// groups that hold text and keep a size of their own.
const lineTextMaxHeight = 27

// checkTextGrew fails for each single-line text that is not at least scale
// times as tall as at the usual size: its box was clipped or its size never
// followed the desktop.
func checkTextGrew(t *testing.T, base, tt *ui.Tester, scale float32) {
	t.Helper()
	for _, text := range base.Texts() {
		usual, ok := textHeight(base, text)
		if !ok || usual > lineTextMaxHeight {
			continue
		}
		got, ok := textHeight(tt, text)
		if !ok {
			continue
		}
		if got < usual*scale*0.95 {
			t.Errorf("%q is %vpx tall, want at least %vpx: %vpx at the usual size", text, got, usual*scale*0.95, usual)
		}
	}
}

// checkNoTextOverlap fails for two texts whose boxes cross one another where
// they do not at the usual size. A box inside another is a label around its
// content, not an overlap.
func checkNoTextOverlap(t *testing.T, base, tt *ui.Tester) {
	t.Helper()
	crossing := func(tt *ui.Tester) map[[2]string]bool {
		found := map[[2]string]bool{}
		texts := tt.Texts()
		for i, a := range texts {
			ra, ok := tt.Find(a)
			if !ok || ra.W <= 0 || ra.H <= 0 {
				continue
			}
			for _, b := range texts[i+1:] {
				rb, ok := tt.Find(b)
				if !ok || rb.W <= 0 || rb.H <= 0 || a == b {
					continue
				}
				if overlapArea(ra, rb) > 2 && !contains(ra, rb) && !contains(rb, ra) {
					found[[2]string{a, b}] = true
				}
			}
		}
		return found
	}
	usual := crossing(base)
	for pair := range crossing(tt) {
		if !usual[pair] {
			t.Errorf("%q and %q overlap", pair[0], pair[1])
		}
	}
}

func overlapArea(a, b ui.Rect) float32 {
	w := min(a.X+a.W, b.X+b.W) - max(a.X, b.X)
	h := min(a.Y+a.H, b.Y+b.H) - max(a.Y, b.Y)
	if w <= 0 || h <= 0 {
		return 0
	}
	return w * h
}

func contains(outer, inner ui.Rect) bool {
	const slack = 0.5
	return inner.X >= outer.X-slack && inner.Y >= outer.Y-slack &&
		inner.X+inner.W <= outer.X+outer.W+slack && inner.Y+inner.H <= outer.Y+outer.H+slack
}
