package components

import (
	"slices"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/icons"
	"einfach-mail/internal/ui/theme"
)

type infoApp struct {
	revision
	spec    InfoBarSpec
	visible bool
	actions int
}

func (a *infoApp) view() {
	ui.Column().Style(s.Padding(theme.SpaceL), s.Gap(theme.SpaceM)).Children(func() {
		ui.Button("Show").Key("show").OnClick(func() {
			a.visible = true
			a.bump()
		})
		ui.Button("Change").Key("change").OnClick(func() {
			a.spec.Message = "Sync failed"
			a.bump()
		})
		ui.Show(following(&a.revision, func() bool { return a.visible }), func() {
			InfoBar(following(&a.revision, a.bar))
		})
	})
}

func (a *infoApp) bar() InfoBarSpec {
	spec := a.spec
	if spec.ActionLabel != "" {
		spec.OnAction = func() { a.actions++ }
	}
	return spec
}

func TestInfoBarSeverityStylesKeepTheirContrast(t *testing.T) {
	tones := []theme.Tone{theme.ToneInfo, theme.ToneSuccess, theme.ToneWarning, theme.ToneError}
	for _, dark := range []bool{false, true} {
		p := theme.For(dark)
		for _, tone := range tones {
			name := tone.String() + "/light"
			if dark {
				name = tone.String() + "/dark"
			}
			t.Run(name, func(t *testing.T) {
				app := &infoApp{visible: true, spec: InfoBarSpec{ID: "bar", Tone: tone, Message: "Something happened"}}
				tt := newTester(t, app.view, 500, 300, ui.TesterOptions{Dark: dark})
				colors := p.StatusColors(tone)
				bar, ok := tt.AccessByRole(ui.RoleStatus, "")
				if !ok {
					t.Fatalf("no status bar; texts %q", tt.Texts())
				}
				fill := softOf(p, tone).Over(p.Content)

				// The fill, sampled at the bar's right end where no text sits.
				assertColor(t, "fill is the tone's soft token", pixelAt(tt, bar.Bounds.X+bar.Bounds.W-12, bar.Bounds.Y+bar.Bounds.H/2), fill)
				assertColor(t, "border at 40 %", pixelAt(tt, bar.Bounds.X+bar.Bounds.W/2, bar.Bounds.Y), colors.Border.Alpha(0.4).Over(fill))

				if got := theme.ContrastRatio(colors.Text, fill); got < 4.5 {
					t.Errorf("message text on the tint: %.2f:1, want at least 4.5", got)
				}
				if got := theme.ContrastRatio(colors.Border, fill); got < 3 {
					t.Errorf("border on the tint: %.2f:1, want at least 3", got)
				}
				if got := theme.ContrastRatio(colors.Icon, fill); got < 3 {
					t.Errorf("icon on the tint: %.2f:1, want at least 3", got)
				}
			})
		}
	}
}

// softOf is the design's soft tint of a tone, which fills a banner.
func softOf(p theme.Palette, tone theme.Tone) s.Color {
	switch tone {
	case theme.ToneSuccess:
		return p.SuccessSoft
	case theme.ToneWarning:
		return p.WarningSoft
	case theme.ToneError:
		return p.DangerSoft
	default:
		return p.InfoSoft
	}
}

func TestInfoBarTonesDifferFromEachOther(t *testing.T) {
	seen := map[string]theme.Tone{}
	for _, tone := range []theme.Tone{theme.ToneInfo, theme.ToneSuccess, theme.ToneWarning, theme.ToneError} {
		app := &infoApp{visible: true, spec: InfoBarSpec{ID: "bar", Tone: tone, Message: "Message"}}
		tt := newTester(t, app.view, 500, 300)
		bar, _ := tt.AccessByRole(ui.RoleStatus, "")
		px := pixelAt(tt, bar.Bounds.X+bar.Bounds.W/2, bar.Bounds.Y)
		key := string([]byte{px.R, px.G, px.B})
		if other, dup := seen[key]; dup {
			t.Errorf("%v and %v have the same border color %+v", tone, other, px)
		}
		seen[key] = tone
	}
}

func TestInfoBarRoleDecidesPoliteOrAssertive(t *testing.T) {
	tests := []struct {
		name     string
		alert    bool
		wantRole ui.AccessRole
	}{
		{name: "status", alert: false, wantRole: ui.RoleStatus},
		{name: "alert", alert: true, wantRole: ui.RoleAlert},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			app := &infoApp{visible: true, spec: InfoBarSpec{ID: "bar", Message: "Saved", Alert: tc.alert}}
			tt := newTester(t, app.view, 500, 300)
			if _, ok := tt.AccessByRole(tc.wantRole, ""); !ok {
				t.Errorf("no %v element; %d elements in the tree", tc.wantRole, len(tt.AccessAll()))
			}
		})
	}
}

func TestInfoBarStatusReadsPolitelyWhenItsMessageChanges(t *testing.T) {
	// A live region is announced when its text changes, not when it first
	// appears, so the status bar is on screen before the change.
	app := &infoApp{visible: true, spec: InfoBarSpec{ID: "bar", Message: "Syncing"}}
	tt := newTester(t, app.view, 500, 300)
	tt.UseScreenReader()
	if got := tt.Announcements(); len(got) != 0 {
		t.Fatalf("read %q before anything changed", got)
	}
	if err := tt.Click("Change"); err != nil {
		t.Fatal(err)
	}
	if got := tt.Announcements(); !slices.Contains(got, "Sync failed") {
		t.Errorf("polite announcements = %q, want the new message", got)
	}
	if got := tt.Alerts(); len(got) != 0 {
		t.Errorf("a status must not be an alert: %q", got)
	}
}

func TestInfoBarAlertIsReadAtOnceWhenItAppears(t *testing.T) {
	app := &infoApp{spec: InfoBarSpec{ID: "bar", Tone: theme.ToneError, Message: "Sync failed", Alert: true}}
	tt := newTester(t, app.view, 500, 300)
	tt.UseScreenReader()
	if got := tt.Alerts(); len(got) != 0 {
		t.Fatalf("read %q before the bar appeared", got)
	}
	if err := tt.Click("Show"); err != nil {
		t.Fatal(err)
	}
	if got := tt.Alerts(); !slices.Contains(got, "Sync failed") {
		t.Errorf("alerts = %q, want the message", got)
	}
}

func TestInfoBarAccessibleLabelReplacesTheMessageAsName(t *testing.T) {
	app := &infoApp{visible: true, spec: InfoBarSpec{ID: "bar", Message: "3 messages could not be moved", AccessibleLabel: "Move failed"}}
	tt := newTester(t, app.view, 500, 300)
	if _, ok := tt.AccessByRole(ui.RoleStatus, "Move failed"); !ok {
		t.Errorf("the bar is not named by its accessible label; texts %q", tt.Texts())
	}
	if !tt.HasText("3 messages could not be moved") {
		t.Error("the message must still be shown")
	}
}

func TestInfoBarActionResolvesTheNotice(t *testing.T) {
	app := &infoApp{visible: true, spec: InfoBarSpec{ID: "bar", Message: "Offline", ActionLabel: "Retry"}}
	tt := newTester(t, app.view, 500, 300)
	if err := tt.Click("Retry"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyEnter)
	if app.actions != 2 {
		t.Errorf("actions = %d, want a click and an Enter on the focused button", app.actions)
	}
}

func TestInfoBarActionNeedsBothLabelAndHandler(t *testing.T) {
	view := func() {
		InfoBar(Fixed(InfoBarSpec{ID: "a", Message: "No handler", ActionLabel: "Retry"}))
		InfoBar(Fixed(InfoBarSpec{ID: "b", Message: "No label", OnAction: func() {}}))
	}
	tt := newTester(t, view, 500, 300)
	if _, ok := tt.AccessNamed("Retry"); ok {
		t.Error("an action without a handler would be a dead button")
	}
}

func TestInfoBarWrapsALongMessageInsteadOfOverflowing(t *testing.T) {
	long := "This is a long message that keeps going so that it has to wrap onto several lines in a narrow window. "
	app := &infoApp{visible: true, spec: InfoBarSpec{ID: "bar", Message: long + long, ActionLabel: "Retry"}}
	tt := newTester(t, app.view, 320, 400)
	bar, _ := tt.AccessByRole(ui.RoleStatus, "")
	retry := mustAccess(t, tt, "Retry").Bounds
	if bar.Bounds.X+bar.Bounds.W > 320 || retry.X+retry.W > 320 {
		t.Errorf("bar %v and action %v overflow a 320 px window", bar.Bounds, retry)
	}
}

func TestInfoBarUnknownToneReadsAsInfo(t *testing.T) {
	app := &infoApp{visible: true, spec: InfoBarSpec{ID: "bar", Tone: theme.Tone(99), Message: "Odd"}}
	tt := newTester(t, app.view, 500, 300)
	bar := mustRole(t, tt, ui.RoleStatus, "")
	p := theme.Light()
	info := p.StatusColors(theme.ToneInfo)
	assertColor(t, "border", pixelAt(tt, bar.Bounds.X+bar.Bounds.W/2, bar.Bounds.Y), info.Border.Alpha(0.4).Over(p.InfoSoft.Over(p.Content)))
}

func TestInfoBarGlyphsNameTheirTone(t *testing.T) {
	for _, tc := range []struct {
		tone theme.Tone
		want *ui.SVG
	}{
		{theme.ToneInfo, icons.Info},
		{theme.ToneSuccess, icons.CheckCircle},
		{theme.ToneWarning, icons.Warning},
		{theme.ToneError, icons.XCircle},
		{theme.Tone(99), icons.Info},
	} {
		if got := glyphFor(tc.tone); got != tc.want {
			t.Errorf("glyphFor(%v) is not the expected icon", tc.tone)
		}
	}
}

func TestInfoBarFollowsItsSpecInPlace(t *testing.T) {
	app := &infoApp{visible: true, spec: InfoBarSpec{ID: "bar", Message: "Syncing", ActionLabel: "Stop"}}
	tt := newTester(t, app.view, 500, 300)
	if err := tt.Click("Stop"); err != nil {
		t.Fatal(err)
	}
	app.spec = InfoBarSpec{ID: "bar", Tone: theme.ToneError, Message: "Sync failed", Alert: true, ActionLabel: "Retry"}
	app.commit(tt)
	bar := mustRole(t, tt, ui.RoleAlert, "").Bounds
	p := theme.Light()
	assertColor(t, "border", pixelAt(tt, bar.X+bar.W/2, bar.Y), p.StatusColors(theme.ToneError).Border.Alpha(0.4).Over(p.DangerSoft.Over(p.Content)))
	if !tt.Focused("Retry") {
		t.Error("the action lost the focus as the notice changed")
	}
	app.spec.ActionLabel = ""
	app.commit(tt)
	if _, ok := tt.AccessNamed("Retry"); ok {
		t.Error("the action stayed after the notice dropped it")
	}
}

func TestInfoBarIconOverridesTheToneGlyph(t *testing.T) {
	plain := InfoBarSpec{Tone: theme.ToneError}
	if plain.glyph() != icons.XCircle {
		t.Error("a bar without an icon must show its tone's glyph")
	}
	auth := InfoBarSpec{Tone: theme.ToneError, Icon: icons.ShieldWarning}
	if auth.glyph() != icons.ShieldWarning {
		t.Error("the bar's Icon must replace the tone's glyph")
	}
}

func TestInfoBarActionIsAWhiteChip(t *testing.T) {
	for _, dark := range []bool{false, true} {
		p := theme.For(dark)
		app := &infoApp{visible: true, spec: InfoBarSpec{ID: "bar", Message: "Offline", ActionLabel: "Retry"}}
		tt := newTester(t, app.view, 500, 300, ui.TesterOptions{Dark: dark})
		chip := mustAccess(t, tt, "Retry").Bounds
		if chip.H < theme.ControlHeightSmall-1 || chip.H > theme.ControlHeightSmall+1 {
			t.Errorf("dark=%v: the action is %v px high, want 28", dark, chip.H)
		}
		assertColor(t, "chip fill", pixelAt(tt, chip.X+3, chip.Y+chip.H/2), p.Card)
	}
}
