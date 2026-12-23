package components

import (
	"bytes"
	"image"
	"slices"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/icons"
	"einfach-mail/internal/ui/theme"
)

type pillMenuApp struct {
	disabled bool
	spin     bool
	chosen   []string
	clicks   int
}

func (a *pillMenuApp) view() {
	theme.Install(false)
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(theme.SpaceXL)).Children(func() {
		ui.Row().Key("row").Children(func() {
			GlassPillGroup("more", "More actions",
				GlassPillAction{
					ID: "more", Label: "More", Icon: icons.More, Disabled: a.disabled,
					OnClick: func() { a.clicks++ },
					Menu: func(m *ui.Menu) {
						// TODO(mygo 1.0): this handler changes a.chosen, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
						m.Item("Copy to…").OnClick(func() {
							a.chosen = append(a.chosen, "copy")
						})
						m.Separator()
						m.Item("Remove").Danger().OnClick(func() {
							a.chosen = append(a.chosen, "remove")
						})
					},
				},
			)
			GlassIconButton(GlassPillAction{ID: "sync", Label: "Sync", Icon: icons.Sync, Spin: a.spin})
		})
	})
}

func TestGlassPillMenuActionOpensItsMenuAndRunsTheChosenItemNotOnClick(t *testing.T) {
	app := &pillMenuApp{}
	tt := ui.NewTester(app.view, 500, 300)
	if err := tt.Click("More"); err != nil {
		t.Fatal(err)
	}
	if got := tt.Menu(); !slices.Equal(got, []string{"Copy to…", "-", "Remove"}) {
		t.Fatalf("menu = %q", got)
	}
	if err := tt.ChooseMenuItem("Remove"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(app.chosen, []string{"remove"}) {
		t.Errorf("chosen = %v, want the Remove item", app.chosen)
	}
	if app.clicks != 0 {
		t.Errorf("a menu action also ran OnClick %d times", app.clicks)
	}
}

func TestGlassPillDisabledMenuActionDoesNotOpen(t *testing.T) {
	app := &pillMenuApp{disabled: true}
	tt := ui.NewTester(app.view, 500, 300)
	_ = tt.Click("More")
	if got := tt.Menu(); got != nil {
		t.Errorf("a disabled menu button opened %q", got)
	}
}

func crop(img *image.RGBA, r image.Rectangle) []byte {
	var buf bytes.Buffer
	for y := r.Min.Y; y < r.Max.Y; y++ {
		off := img.PixOffset(r.Min.X, y)
		buf.Write(img.Pix[off : off+4*r.Dx()])
	}
	return buf.Bytes()
}

func TestGlassIconButtonTurnsItsGlyphOnlyWhileSpinning(t *testing.T) {
	for _, spin := range []bool{false, true} {
		app := &pillMenuApp{spin: spin}
		tt := ui.NewTester(app.view, 500, 300)
		info := mustRole(t, tt, ui.RoleButton, "Sync")
		b := info.Bounds
		area := image.Rect(int(b.X), int(b.Y), int(b.X+b.W), int(b.Y+b.H))
		before := crop(tt.Image(), area)
		tt.Advance(250 * time.Millisecond)
		tt.Frame()
		after := crop(tt.Image(), area)
		if changed := !bytes.Equal(before, after); changed != spin {
			t.Errorf("spin=%v: the glyph changed between frames = %v", spin, changed)
		}
	}
}

type toastCloseApp struct {
	pending []func()
	closed  int
}

func (a *toastCloseApp) view() {
	theme.Install(false)
	for _, fn := range a.pending {
		fn()
	}
	a.pending = nil
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() { ui.Text("Workspace") })
	FeedbackHost()
}

func (a *toastCloseApp) show(tt *ui.Tester, spec StatusToastSpec) {
	spec.OnClose = func() { a.closed++ }
	a.pending = append(a.pending, func() { ShowStatusToast(spec) })
	tt.Frame()
	tt.Advance(500 * time.Millisecond)
}

func TestStatusToastOnCloseRunsOnceWhenTheToastTimesOutOrIsDismissed(t *testing.T) {
	app := &toastCloseApp{}
	tt := ui.NewTester(app.view, 800, 400)
	app.show(tt, StatusToastSpec{Kind: StatusSuccess, Message: "Done"})
	if app.closed != 0 {
		t.Fatalf("OnClose ran %d times while the toast is up", app.closed)
	}
	tt.Advance(10 * time.Second)
	if app.closed != 1 {
		t.Errorf("OnClose ran %d times after the toast timed out, want 1", app.closed)
	}

	app.show(tt, StatusToastSpec{Kind: StatusError, Message: "Failed"})
	if err := tt.Click("Dismiss"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if app.closed != 2 {
		t.Errorf("OnClose ran %d times after Dismiss, want 2 in all", app.closed)
	}
}
