package settings

import (
	"github.com/egoist/mygo/ui"

	s "github.com/egoist/mygo/style"

	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/icons"
	"einfach-mail/internal/ui/theme"
)

// Dialog metrics in device-independent pixels at the usual text size.
const (
	// DialogWidth and DialogHeight are the size the dialog opens at, on every
	// section, so it does not jump when the section changes.
	DialogWidth  float32 = 840
	DialogHeight float32 = 640
	// dialogMinWidth and dialogMinHeight are the least the user can resize
	// the dialog to. A window smaller than that holds the dialog at its own
	// size instead.
	dialogMinWidth  float32 = 480
	dialogMinHeight float32 = 360
	// dialogMargin is the gap kept to the window's edges when the window is
	// too small for the opening size.
	dialogMargin float32 = 16
	// dialogSidebarWidth is the width of the section list. A dialog narrower
	// than dialogSplitWidth swaps it for a strip of sections above the pane.
	dialogSidebarWidth float32 = 200
	dialogSplitWidth   float32 = 640
	// dialogHeaderHeight is the height of the strips that move the dialog.
	dialogHeaderHeight float32 = 52
	// dialogEdge is the thickness of a resize handle along an edge and
	// dialogCorner the size of one at a corner.
	dialogEdge   float32 = 6
	dialogCorner float32 = 14
)

// DialogSpec describes how the host shows the Settings dialog.
type DialogSpec struct {
	// CanClose says the dialog may close now, and is followed. While it is
	// false, the close button is disabled and Escape and a click on the scrim
	// do nothing, so a user with no account is never left on a screen with
	// nothing to use. Nil means it cannot close.
	CanClose func() bool
	// OnClose runs when the user closes the dialog with the close button,
	// Escape or a click on the scrim, and CanClose is true.
	OnClose func()
	// Shortcuts are the window's shortcuts, which the dialog passes on while
	// it shows: a modal dialog keeps the keyboard, so shortcuts built outside
	// it wait.
	Shortcuts []DialogShortcut
	// TopInset is the height, in pixels, of the window's own title bar, and is
	// followed. The scrim and the dialog start below it. Nil means no title
	// bar.
	TopInset func() float32
	// TitleBar builds the window's title bar again, in the TopInset the dialog
	// leaves free. A modal dialog takes the pointer of the whole window, so
	// this copy is what keeps the caption buttons and the drag area in reach
	// while the dialog shows, even when it cannot close. It must look like the
	// bar it covers and bind no focus target that bar binds. It is required
	// with a TopInset.
	TitleBar func()
}

func (d DialogSpec) canClose() bool { return d.CanClose != nil && d.CanClose() }

// close runs OnClose if the dialog may close now.
func (d DialogSpec) close() {
	if d.canClose() && d.OnClose != nil {
		d.OnClose()
	}
}

// DialogShortcut is a window shortcut that still works over the dialog.
type DialogShortcut struct {
	Mods ui.Modifiers
	Key  ui.Key
	Run  func()
}

// dialogFrame is where the dialog sits in the window. Until the user moves or
// resizes it, it opens at its natural size, centered; after that it keeps the
// rectangle the user gave it, clamped into the window as it changes so a
// smaller window never leaves it off screen.
type dialogFrame struct {
	placed     bool
	x, y, w, h float32
}

type rect struct{ x, y, w, h float32 }

func (r rect) right() float32  { return r.x + r.w }
func (r rect) bottom() float32 { return r.y + r.h }

// fit returns the dialog's rectangle in a ww by wh window at the given scale.
func (f *dialogFrame) fit(ww, wh, scale float32) rect {
	minW, minH := min(dialogMinWidth*scale, ww), min(dialogMinHeight*scale, wh)
	if !f.placed {
		w := clamp(DialogWidth, minW, max(ww-2*dialogMargin, minW))
		h := clamp(DialogHeight, minH, max(wh-2*dialogMargin, minH))
		return rect{(ww - w) / 2, (wh - h) / 2, w, h}
	}
	w, h := clamp(f.w, minW, ww), clamp(f.h, minH, wh)
	return rect{clamp(f.x, 0, ww-w), clamp(f.y, 0, wh-h), w, h}
}

func (f *dialogFrame) set(r rect) {
	f.placed, f.x, f.y, f.w, f.h = true, r.x, r.y, r.w, r.h
}

// move shifts the dialog by dx, dy and keeps it inside the window.
func (f *dialogFrame) move(from rect, dx, dy, ww, wh, scale float32) {
	r := from
	r.x, r.y = r.x+dx, r.y+dy
	f.set(rect{clamp(r.x, 0, ww-r.w), clamp(r.y, 0, wh-r.h), r.w, r.h})
}

// resizeEdges say which edges a resize handle moves.
type resizeEdges struct{ left, right, top, bottom bool }

// resize drags the edges of from by dx, dy. The dragged edges stop at the
// window's edge and at the least size, and the opposite edges stay still.
func (f *dialogFrame) resize(from rect, e resizeEdges, dx, dy, ww, wh, scale float32) {
	minW, minH := min(dialogMinWidth*scale, ww), min(dialogMinHeight*scale, wh)
	left, right, top, bottom := from.x, from.right(), from.y, from.bottom()
	if e.left {
		left = clamp(left+dx, 0, right-minW)
	}
	if e.right {
		right = clamp(right+dx, left+minW, ww)
	}
	if e.top {
		top = clamp(top+dy, 0, bottom-minH)
	}
	if e.bottom {
		bottom = clamp(bottom+dy, top+minH, wh)
	}
	f.set(rect{left, top, right - left, bottom - top})
}

func clamp(v, lo, hi float32) float32 {
	if hi < lo {
		hi = lo
	}
	return min(max(v, lo), hi)
}

// Frame returns where the dialog was last placed, in window coordinates.
func (v *View) Frame() (x, y, w, h float32) {
	return v.frame.x, v.frame.y, v.frame.w, v.frame.h
}

// dialogRoom is where the dialog can be: the window below its title bar.
type dialogRoom struct {
	window ui.Reader[ui.Size]
	inset  func() float32
}

// area returns the size of the room and how far down the window it starts.
func (r dialogRoom) area() (width, height, top float32) {
	size := r.window.Get()
	if r.inset != nil {
		top = min(max(r.inset(), 0), size.Height)
	}
	return size.Width, size.Height - top, top
}

// place returns the dialog's rectangle in room, relative to the room's top.
func (v *View) place(room dialogRoom) rect {
	v.placed.Follow()
	ww, wh, _ := room.area()
	return v.dialog.fit(ww, wh, theme.Scale())
}

// BuildDialog draws the Settings dialog over the window: a scrim, and a panel
// with the section list beside the section pane. The user can move the panel
// by its header strips and resize it from its edges and corners. Call it
// inside the ui.Show that says the dialog is open.
func (v *View) BuildDialog(spec DialogSpec) {
	p := theme.Of()
	room := dialogRoom{window: ui.Current().Size(), inset: spec.TopInset}
	frame := ui.NewMemo(func() rect { return v.place(room) })
	top := ui.NewMemo(func() float32 {
		_, _, top := room.area()
		return top
	})
	ui.Watch(func() rect {
		r := frame.Get()
		r.y += top.Get()
		return r
	}, func(r, _ rect) { v.frame = r })

	ui.Overlay(func() {
		backdrop := ui.Row().Key("settings-backdrop").
			Style(
				s.Position(s.Absolute), s.Top(func() float32 { return top.Get() }),
				s.Left(0), s.Right(0), s.Bottom(0), s.Background(p.Overlay),
			).
			Modal().
			OverlayShortcut(0, ui.KeyEscape, spec.close)
		for _, sc := range spec.Shortcuts {
			if sc.Run != nil {
				backdrop.OverlayShortcut(sc.Mods, sc.Key, sc.Run)
			}
		}
		backdrop.Children(func() {
			// The scrim is its own element behind the panel, so a click on
			// anything drawn above it, such as a nested modal or a toast, is
			// not a click on the scrim.
			ui.Box().Key("settings-scrim").
				Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0)).
				OnClick(spec.close)
			v.buildDialogPanel(spec, room, frame)
		})
		if spec.TitleBar != nil {
			ui.Column().Key("settings-title-bar").
				Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0)).
				Children(spec.TitleBar)
		}
	})
}

func (v *View) buildDialogPanel(spec DialogSpec, room dialogRoom, frame *ui.Memo[rect]) {
	p := theme.Of()
	split := ui.NewMemo(func() bool { return frame.Get().w >= dialogSplitWidth*theme.Scale() })
	ui.Column().Key("settings-dialog").
		Style(
			s.Position(s.Absolute),
			s.Left(func() float32 { return frame.Get().x }),
			s.Top(func() float32 { return frame.Get().y }),
			s.Width(func() float32 { return frame.Get().w }),
			s.Height(func() float32 { return frame.Get().h }),
			s.Background(p.Card), s.BorderWidth(1), s.BorderColor(p.HairlineStrong), s.Radius(theme.RadiusL),
			s.Shadow(
				s.BoxShadow{Y: 16, Blur: 48, Color: p.ShadowKey},
				s.BoxShadow{Y: 4, Blur: 12, Color: p.ShadowAmbient},
			),
			s.Overflow(s.Clip),
		).
		Role(ui.RoleDialog).
		Label("Settings").
		// An element takes the pointer only with a handler: without one, a
		// press on a bare part of the panel reaches the scrim behind it.
		OnHover(func(bool) {}).
		Children(func() {
			ui.Row().Key("settings-body").Style(s.Grow(1), s.MinHeight(0), s.Align(s.Stretch)).Children(func() {
				ui.Show(split, func() { v.buildDialogSidebar(room) })
				v.buildDialogPane(spec, room, split)
			})
			v.buildResizeHandles(room)
		})
}

// buildDialogSidebar is the 200 px list of sections, with its own header strip
// that moves the dialog.
func (v *View) buildDialogSidebar(room dialogRoom) {
	p := theme.Of()
	ui.Column().Key("settings-sections").
		Style(
			s.Width(theme.Length(dialogSidebarWidth)), s.NoShrink(true),
			s.Background(p.Navigation), s.BorderColor(p.Divider), s.BorderWidth(0, 1, 0, 0),
		).
		Role(ui.RoleGroup).
		Label("Settings sections").
		Children(func() {
			header := ui.Row().Key("settings-sidebar-header").
				Style(
					s.Height(theme.Length(dialogHeaderHeight)), s.NoShrink(true), s.Align(s.Center),
					s.Padding(0, theme.SpaceL), s.Cursor(s.CursorMove),
				)
			header.Children(func() {
				ui.Text("Settings").
					Style(s.FontWeight(s.Bold), s.FontSize(theme.BodyLarge), s.TextColor(p.Text), s.SingleLine(true))
			})
			v.dragFrom(header, room)
			ui.Column().Key("settings-section-list").
				Style(s.Padding(0, theme.SpaceS, theme.SpaceS), s.Gap(theme.SpaceXXS)).
				Children(func() {
					for _, sec := range v.sections() {
						v.buildSectionItem(sec)
					}
				})
		})
}

func (v *View) buildSectionItem(sec Section) {
	components.NavItem(components.NavItemSpec{
		ID:          sectionNavID(sec),
		Label:       components.Fixed(sec.Title()),
		Icon:        sectionIcon(sec),
		IconColor:   sectionHue(theme.Of(), sec),
		Destination: true,
		Selected:    func() bool { return v.state.Section() == sec },
		Focus:       v.sectionFocus.Target(sec),
		OnClick:     func() { v.state.SetSection(sec) },
	})
}

// buildDialogPane is the section pane: a header strip with the section title
// and the close button above the scrolling content.
func (v *View) buildDialogPane(spec DialogSpec, room dialogRoom, split *ui.Memo[bool]) {
	p := theme.Of()
	ui.Column().Key("settings-pane").Style(s.Grow(1), s.MinWidth(0)).Children(func() {
		header := ui.Row().Key("settings-pane-header").
			Style(
				s.Height(theme.Length(dialogHeaderHeight)), s.NoShrink(true), s.Align(s.Center), s.Gap(theme.SpaceM),
				s.PaddingStart(theme.SpaceXL), s.PaddingEnd(theme.SpaceM), s.Cursor(s.CursorMove),
			)
		header.Children(func() {
			ui.Text(func() string { return v.currentSection().Title() }).
				Role(ui.RoleHeading).
				Level(2).
				Style(
					s.FontWeight(s.Bold), s.FontSize(theme.Subhead), s.TextColor(p.Text),
					s.SingleLine(true), s.Grow(1), s.MinWidth(0),
				)
			buildCloseButton(spec)
		})
		v.dragFrom(header, room)
		ui.Show(func() bool { return !split.Get() }, v.buildSectionStrip)
		ui.ScrollView().Key("settings-scroll").Style(s.Grow(1), s.Basis(0), s.MinHeight(0)).Children(func() {
			ui.DynamicOn(v.currentSection, v.buildSectionPage)
		})
	})
}

func (v *View) buildSectionPage(sec Section) {
	ui.Column().Key(sectionPageID(sec)).
		Style(s.Padding(theme.SpaceXS, theme.SpaceXL, theme.SpaceXL), s.Gap(theme.SpaceL)).
		Children(func() { v.buildSection(sec) })
}

func buildCloseButton(spec DialogSpec) {
	p := theme.Of()
	size := theme.Length(theme.ControlHeight)
	ui.ButtonBase().Key("settings-close").
		Label("Close settings").
		Tooltip("Close settings").
		Style(
			s.Width(size), s.Height(size), s.NoShrink(true), s.Padding(0), s.Radius(theme.RadiusPill),
			s.Background(p.ListHover), s.TextColor(p.TextMuted),
			s.Hover(s.TextColor(p.Text)),
			s.Pressed(s.Background(p.Active), s.TextColor(p.Text)),
			s.Disabled(s.Background(s.Transparent), s.TextColor(p.TextDisabled)),
		).
		Disabled(func() bool { return !spec.canClose() }).
		OnClick(spec.close).
		Children(func() {
			ui.Icon(icons.Close).Style(s.FontSize(theme.Length(16)), s.Margin(0, s.AutoMargin))
		})
}

// buildSectionStrip is the row of sections a narrow dialog shows in place of
// the section list.
func (v *View) buildSectionStrip() {
	ui.Row().Key("settings-compact-sections").
		Role(ui.RoleTabList).
		Label("Settings sections").
		Style(s.Wrap(true), s.Gap(theme.SpaceS), s.Padding(0, theme.SpaceXL, theme.SpaceS)).
		Children(func() {
			for _, sec := range v.sections() {
				v.buildSectionTab(sec)
			}
		})
}

func (v *View) buildSectionTab(sec Section) {
	p := theme.Of()
	selected := ui.NewMemo(func() bool { return v.state.Section() == sec })
	active := s.Background(p.ListActive)
	ui.ButtonBase().Key(sectionNavID(sec)+"-compact").
		Role(ui.RoleTab).
		Label(sec.Title()).
		AccessSelected(selected).
		Style(
			s.Padding(theme.SpaceXS, theme.SpaceM), s.Radius(theme.RadiusControl),
			s.BorderWidth(1), s.BorderColor(p.Divider),
			s.Hover(s.Background(p.ListHover)),
			s.When(selected, s.BorderColor(p.Primary), active, s.Hover(active)),
		).
		OnClick(func() { v.state.SetSection(sec) }).
		Children(func() {
			ui.Text(sec.Title()).Style(s.FontSize(theme.Body), s.When(selected, s.FontWeight(s.Bold)))
		})
}

// onDrag runs step with each move of a drag of el by the primary button.
func onDrag(el ui.Element, step func(dx, dy float32)) {
	var last ui.Point
	held := false
	el.OnPointer(func(ev ui.PointerEvent) {
		switch ev.Kind {
		case ui.PointerPress:
			held, last = ev.Button == 0, ev.Window
		case ui.PointerMove:
			dx, dy := ev.Window.X-last.X, ev.Window.Y-last.Y
			if held && (dx != 0 || dy != 0) {
				last = ev.Window
				step(dx, dy)
			}
		case ui.PointerRelease, ui.PointerCancel:
			held = false
		}
	})
}

// dragFrom makes header move the dialog while the pointer drags it.
func (v *View) dragFrom(header ui.Element, room dialogRoom) {
	onDrag(header, func(dx, dy float32) {
		ww, wh, _ := room.area()
		v.dialog.move(v.place(room), dx, dy, ww, wh, theme.Scale())
		v.placed.Bump()
	})
}

// resizeHandle is a thin strip on an edge or a square at a corner.
type resizeHandle struct {
	key    string
	edges  resizeEdges
	cursor s.CursorShape
	place  s.Attr
}

// The corner handles come last, so they sit over the edges' ends.
var resizeHandles = []resizeHandle{
	{"resize-left", resizeEdges{left: true}, s.CursorResizeEW,
		s.Of(s.Left(0), s.Top(dialogCorner), s.Bottom(dialogCorner), s.Width(dialogEdge))},
	{"resize-right", resizeEdges{right: true}, s.CursorResizeEW,
		s.Of(s.Right(0), s.Top(dialogCorner), s.Bottom(dialogCorner), s.Width(dialogEdge))},
	{"resize-top", resizeEdges{top: true}, s.CursorResizeNS,
		s.Of(s.Top(0), s.Left(dialogCorner), s.Right(dialogCorner), s.Height(dialogEdge))},
	{"resize-bottom", resizeEdges{bottom: true}, s.CursorResizeNS,
		s.Of(s.Bottom(0), s.Left(dialogCorner), s.Right(dialogCorner), s.Height(dialogEdge))},
	{"resize-top-left", resizeEdges{top: true, left: true}, s.CursorResizeNWSE,
		s.Of(s.Top(0), s.Left(0), s.Width(dialogCorner), s.Height(dialogCorner))},
	{"resize-top-right", resizeEdges{top: true, right: true}, s.CursorResizeNESW,
		s.Of(s.Top(0), s.Right(0), s.Width(dialogCorner), s.Height(dialogCorner))},
	{"resize-bottom-left", resizeEdges{bottom: true, left: true}, s.CursorResizeNESW,
		s.Of(s.Bottom(0), s.Left(0), s.Width(dialogCorner), s.Height(dialogCorner))},
	{"resize-bottom-right", resizeEdges{bottom: true, right: true}, s.CursorResizeNWSE,
		s.Of(s.Bottom(0), s.Right(0), s.Width(dialogCorner), s.Height(dialogCorner))},
}

func (v *View) buildResizeHandles(room dialogRoom) {
	for _, h := range resizeHandles {
		handle := ui.Box().Key(h.key).Style(s.Position(s.Absolute), s.Cursor(h.cursor), h.place)
		onDrag(handle, func(dx, dy float32) {
			ww, wh, _ := room.area()
			v.dialog.resize(v.place(room), h.edges, dx, dy, ww, wh, theme.Scale())
			v.placed.Bump()
		})
	}
}

func (v *View) currentSection() Section {
	sec := v.state.Section()
	if sec == SectionAccounts && v.accounts.BuildBody == nil {
		return SectionAppearance
	}
	return sec
}
