package settings

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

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
	// CanClose says the dialog may close now. While it is false, the close
	// button is disabled and Escape and a click on the scrim do nothing, so a
	// user with no account is never left on a screen with nothing to use.
	CanClose bool
	// OnClose runs when the user closes the dialog with the close button,
	// Escape or a click on the scrim, and CanClose is true.
	OnClose func()
	// Shortcuts are the window's shortcuts, which the dialog passes on while
	// it shows: a modal dialog keeps the keyboard, so shortcuts built outside
	// it wait.
	Shortcuts []DialogShortcut
	// TopInset is the height, in pixels, of the window's own title bar. The
	// scrim and the dialog start below it, so its caption buttons and drag
	// area stay in reach while the dialog shows, even when it cannot close.
	TopInset float32
}

// DialogShortcut is a window shortcut that still works over the dialog.
type DialogShortcut struct {
	Mods ui.Modifiers
	Key  ui.Key
	Run  func()
}

// dialogFrame is where the dialog sits in the window. Until the user moves or
// resizes it, it opens at its natural size, centered; after that it keeps the
// rectangle the user gave it, clamped into the window on every build so a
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

// Frame returns where the last build placed the dialog, in window
// coordinates.
func (v *View) Frame() (x, y, w, h float32) {
	return v.frame.x, v.frame.y, v.frame.w, v.frame.h
}

// BuildDialog draws the Settings dialog over the window: a scrim, and a panel
// with the section list beside the section pane. The user can move the panel
// by its header strips and resize it from its edges and corners.
func (v *View) BuildDialog(s DialogSpec) {
	c := ui.Current()
	p := theme.Of()
	// TODO(mygo 1.0): c.Size() returns a ui.Reader[ui.Size] (.Get().Width, .Get().Height) in 1.0: read it with Get in a binding to follow it
	ww, wh := c.Size()
	scale := theme.Scale()
	// The dialog lives below the title bar. Its frame is kept relative to the
	// backdrop, which starts at the inset; Frame reports it in window
	// coordinates.
	v.top = min(max(s.TopInset, 0), wh)
	frame := v.dialog.fit(ww, wh-v.top, scale)
	v.frame = rect{frame.x, frame.y + v.top, frame.w, frame.h}

	ui.Overlay(func() {
		// TODO(mygo 1.0): .Top(v.top) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Top(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Background(p.Overlay) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		backdrop := ui.Row().Key("settings-backdrop").
			Style(style.Position(style.Absolute), style.Top(v.top), style.Left(0), style.Right(0), style.Bottom(0), style.Background(p.Overlay)).
			Modal()
		backdrop.Children(func() {
			for _, sc := range s.Shortcuts {
				if backdrop.OverlayShortcut(sc.Mods, sc.Key) && sc.Run != nil {
					sc.Run()
				}
			}
			// The scrim is its own element behind the panel, so a click on
			// anything drawn above it, such as a nested modal or a toast, is
			// not a click on the scrim.
			scrim := ui.Box().Key("settings-scrim").Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0))
			v.buildDialogPanel(p, s, frame, scale)
			// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
			if s.CanClose && (scrim.Clicked() || backdrop.OverlayShortcut(0, ui.KeyEscape)) && s.OnClose != nil {
				s.OnClose()
			}
		})
	})
}

func (v *View) buildDialogPanel(p theme.Palette, s DialogSpec, frame rect, scale float32) ui.Element {
	split := frame.w >= dialogSplitWidth*scale
	// TODO(mygo 1.0): .Left(frame.x) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Left(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Top(frame.y) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Top(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Size(frame.w) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Background(p.Card) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Border(p.HairlineStrong) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Shadow(p.ShadowKey) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Shadow(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Shadow(p.ShadowAmbient) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Shadow(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	panel := ui.Column().Key("settings-dialog").
		Style(style.Position(style.Absolute), style.Left(frame.x), style.Top(frame.y), style.Width(frame.w), style.Height(frame.h), style.Background(p.Card), style.BorderWidth(1), style.BorderColor(p.HairlineStrong), style.Radius(theme.RadiusL), style.Shadow(style.BoxShadow{X: 0, Y: 16, Blur: 48, Spread: 0, Color: p.ShadowKey}, style.BoxShadow{X: 0, Y: 4, Blur: 12, Spread: 0, Color: p.ShadowAmbient}), style.Overflow(style.Clip)).Role(ui.RoleDialog).
		Label("Settings")

	panel.Children(func() {
		ui.Row().Key("settings-body").Style(style.Grow(1), style.MinHeight(0), style.Align(style.Stretch)).Children(func() {
			if split {
				v.buildDialogSidebar(p, frame, scale)
			}
			v.buildDialogPane(p, s, frame, scale, split)
		})
		v.buildResizeHandles(frame, scale)
	})
	return panel
}

// buildDialogSidebar is the 200 px list of sections, with its own header strip
// that moves the dialog.
func (v *View) buildDialogSidebar(p theme.Palette, frame rect, scale float32) {
	// TODO(mygo 1.0): .Background(p.Navigation) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .BorderColor(p.Divider) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Key("settings-sections").
		Style(style.Width(theme.Scaled(dialogSidebarWidth)), style.NoShrink(true), style.Background(p.Navigation), style.BorderColor(p.Divider), style.BorderWidth(0, 1, 0, 0)).
		Role(ui.RoleGroup).
		Label("Settings sections").
		Children(func() {
			header := ui.Row().Key("settings-sidebar-header").
				Style(style.Height(theme.Scaled(dialogHeaderHeight)), style.NoShrink(true), style.Align(style.Center), style.Padding(0, theme.SpaceL, 0, theme.SpaceL), style.Cursor(style.CursorMove))
			header.Children(func() {
				// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("Settings").Style(style.FontWeight(style.Bold), style.FontSize(theme.BodyLarge()), style.TextColor(p.Text), style.SingleLine(true))
			})
			v.dragFrom(header, frame, scale)
			// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
			ui.Column().Key("settings-section-list").
				Padding(0, theme.SpaceS, theme.SpaceS).
				Style(style.Gap(theme.SpaceXXS)).
				Children(func() {
					for _, sec := range v.sections() {
						target := sec
						components.NavItem(components.NavItemSpec{
							ID:          sectionNavID(target),
							Label:       target.Title(),
							Icon:        sectionIcon(target),
							IconColor:   sectionHue(p, target),
							Destination: true,
							Selected:    v.state.Section() == target,
							Focus:       v.sectionFocus.Handle(target),
							OnClick:     func() { v.state.SetSection(target) },
						})
					}
				})
		})
}

// buildDialogPane is the section pane: a header strip with the section title
// and the close button above the scrolling content.
func (v *View) buildDialogPane(p theme.Palette, s DialogSpec, frame rect, scale float32, split bool) {
	sec := v.currentSection()
	ui.Column().Key("settings-pane").Style(style.Grow(1), style.MinWidth(0)).Children(func() {
		header := ui.Row().Key("settings-pane-header").
			Style(style.Height(theme.Scaled(dialogHeaderHeight)), style.NoShrink(true), style.Align(style.Center), style.Gap(theme.SpaceM), style.PaddingStart(theme.SpaceXL), style.PaddingEnd(theme.SpaceM), style.Cursor(style.CursorMove))
		header.Children(func() {
			// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(sec.Title()).
				Role(ui.RoleHeading).
				Level(2).
				Style(style.FontWeight(style.Bold), style.FontSize(theme.Subhead()), style.TextColor(p.Text), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
			v.buildCloseButton(p, s)
		})
		v.dragFrom(header, frame, scale)
		if !split {
			v.buildSectionStrip(p)
		}
		ui.ScrollView().Key("settings-scroll").Style(style.Grow(1), style.Basis(0), style.MinHeight(0)).Children(func() {
			// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
			ui.Column().Key(sectionPageID(sec)).
				Padding(theme.SpaceXS, theme.SpaceXL, theme.SpaceXL).
				Style(style.Gap(theme.SpaceL)).
				Children(func() { v.buildSection(sec) })
		})
	})
}

func (v *View) buildCloseButton(p theme.Palette, s DialogSpec) {
	size := theme.Scaled(theme.ControlHeight)
	btn := ui.ButtonBase().Key("settings-close").
		Label("Close settings").
		Tooltip("Close settings").
		Style(style.Width(size), style.Height(size), style.NoShrink(true), style.Padding(0), style.Radius(theme.RadiusPill)).
		Disabled(!s.CanClose)
	glyph := p.TextMuted
	// TODO(mygo 1.0): Pressed() is gone: style the press with s.Pressed(…), or use .OnPointer
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	switch {
	case !s.CanClose:
		glyph = p.TextDisabled
	case btn.Pressed():
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		btn.Background(p.Active)
		glyph = p.Text
	case btn.Hovered():
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		btn.Background(p.ListHover)
		glyph = p.Text
	default:
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		btn.Background(p.ListHover)
	}
	if s.CanClose && s.OnClose != nil {
		btn.OnClick(s.OnClose)
	}
	btn.Children(func() {
		// TODO(mygo 1.0): .TextColor(glyph) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Icon(icons.Close).Style(style.FontSize(theme.Scaled(16)), style.TextColor(glyph), style.Margin(0, style.AutoMargin))
	})
}

// buildSectionStrip is the row of sections a narrow dialog shows in place of
// the section list.
func (v *View) buildSectionStrip(p theme.Palette) {
	ui.Row().Key("settings-compact-sections").
		Role(ui.RoleTabList).
		Label("Settings sections").
		Style(style.Wrap(true), style.Gap(theme.SpaceS), style.Padding(0, theme.SpaceXL, theme.SpaceS, theme.SpaceXL)).
		Children(func() {
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for _, sec := range v.sections() {
				target := sec
				selected := v.state.Section() == target
				// TODO(mygo 1.0): .Border(p.Divider) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				btn := ui.ButtonBase().Key(sectionNavID(target)+"-compact").
					Role(ui.RoleTab).
					Label(target.Title()).
					AccessSelected(selected).
					Style(style.Padding(theme.SpaceXS, theme.SpaceM), style.Radius(theme.RadiusControl), style.BorderWidth(1), style.BorderColor(p.Divider))
				// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
				if selected {
					// TODO(mygo 1.0): .BorderColor is an attribute now: put s.BorderColor(…) in the element's Style, given a signal or a function of the state
					// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
					btn.Background(p.ListActive).BorderColor(p.Primary)
				} else if btn.Hovered() {
					// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
					btn.Background(p.ListHover)
				}
				btn.OnClick(func() { v.state.SetSection(target) })
				btn.Children(func() {
					label := ui.Text(target.Title()).Style(style.FontSize(theme.Body()))
					if selected {
						// TODO(mygo 1.0): .Bold is an attribute now: put s.FontWeight(s.Bold) in the element's Style, given a signal or a function of the state
						label.Bold()
					}
				})
			}
		})
}

// dragFrom makes header move the dialog while the pointer drags it.
func (v *View) dragFrom(header ui.Element, frame rect, scale float32) {
	c := ui.Current()
	// TODO(mygo 1.0): c.Size() returns a ui.Reader[ui.Size] (.Get().Width, .Get().Height) in 1.0: read it with Get in a binding to follow it
	ww, wh := c.Size()
	wh -= v.top
	// TODO(mygo 1.0): Dragged is gone: .OnPointer gets the moves of a press on the element (Kind ui.PointerMove, X and Y in its box) wherever the pointer goes; .Draggable(offset, ui.DraggableOptions{…}) moves it with a *ui.Signal[ui.Point]
	if dx, dy, ok := header.Dragged(); ok && (dx != 0 || dy != 0) {
		v.dialog.move(frame, dx, dy, ww, wh, scale)
	}
}

// buildResizeHandles puts a thin handle on each edge and a larger one on each
// corner. The corner handles come last, so they sit over the edges' ends.
func (v *View) buildResizeHandles(frame rect, scale float32) {
	c := ui.Current()
	// TODO(mygo 1.0): c.Size() returns a ui.Reader[ui.Size] (.Get().Width, .Get().Height) in 1.0: read it with Get in a binding to follow it
	ww, wh := c.Size()
	wh -= v.top
	edge, corner := dialogEdge, dialogCorner
	handles := []struct {
		key    string
		edges  resizeEdges
		cursor style.CursorShape
		place  func(*ui.Element)
	}{
		{"resize-left", resizeEdges{left: true}, style.CursorResizeEW, func(e *ui.Element) {
			// TODO(mygo 1.0): .Width is an attribute now: put s.Width(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Bottom is an attribute now: put s.Bottom(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Top is an attribute now: put s.Top(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Left is an attribute now: put s.Left(…) in the element's Style, given a signal or a function of the state
			e.Left(0).Top(corner).Bottom(corner).Width(edge)
		}},
		{"resize-right", resizeEdges{right: true}, style.CursorResizeEW, func(e *ui.Element) {
			// TODO(mygo 1.0): .Width is an attribute now: put s.Width(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Bottom is an attribute now: put s.Bottom(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Top is an attribute now: put s.Top(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Right is an attribute now: put s.Right(…) in the element's Style, given a signal or a function of the state
			e.Right(0).Top(corner).Bottom(corner).Width(edge)
		}},
		{"resize-top", resizeEdges{top: true}, style.CursorResizeNS, func(e *ui.Element) {
			// TODO(mygo 1.0): .Height is an attribute now: put s.Height(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Right is an attribute now: put s.Right(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Left is an attribute now: put s.Left(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Top is an attribute now: put s.Top(…) in the element's Style, given a signal or a function of the state
			e.Top(0).Left(corner).Right(corner).Height(edge)
		}},
		{"resize-bottom", resizeEdges{bottom: true}, style.CursorResizeNS, func(e *ui.Element) {
			// TODO(mygo 1.0): .Height is an attribute now: put s.Height(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Right is an attribute now: put s.Right(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Left is an attribute now: put s.Left(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Bottom is an attribute now: put s.Bottom(…) in the element's Style, given a signal or a function of the state
			e.Bottom(0).Left(corner).Right(corner).Height(edge)
		}},
		{"resize-top-left", resizeEdges{top: true, left: true}, style.CursorResizeNWSE, func(e *ui.Element) {
			// TODO(mygo 1.0): .Size is an attribute now: put s.Width(…), s.Height(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Left is an attribute now: put s.Left(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Top is an attribute now: put s.Top(…) in the element's Style, given a signal or a function of the state
			e.Top(0).Left(0).Size(corner, corner)
		}},
		{"resize-top-right", resizeEdges{top: true, right: true}, style.CursorResizeNESW, func(e *ui.Element) {
			// TODO(mygo 1.0): .Size is an attribute now: put s.Width(…), s.Height(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Right is an attribute now: put s.Right(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Top is an attribute now: put s.Top(…) in the element's Style, given a signal or a function of the state
			e.Top(0).Right(0).Size(corner, corner)
		}},
		{"resize-bottom-left", resizeEdges{bottom: true, left: true}, style.CursorResizeNESW, func(e *ui.Element) {
			// TODO(mygo 1.0): .Size is an attribute now: put s.Width(…), s.Height(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Left is an attribute now: put s.Left(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Bottom is an attribute now: put s.Bottom(…) in the element's Style, given a signal or a function of the state
			e.Bottom(0).Left(0).Size(corner, corner)
		}},
		{"resize-bottom-right", resizeEdges{bottom: true, right: true}, style.CursorResizeNWSE, func(e *ui.Element) {
			// TODO(mygo 1.0): .Size is an attribute now: put s.Width(…), s.Height(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Right is an attribute now: put s.Right(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Bottom is an attribute now: put s.Bottom(…) in the element's Style, given a signal or a function of the state
			e.Bottom(0).Right(0).Size(corner, corner)
		}},
	}
	for _, h := range handles {
		// TODO(mygo 1.0): .Cursor(h.cursor) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Cursor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		handle := ui.Box().Key(h.key).Style(style.Position(style.Absolute), style.Cursor(h.cursor))
		h.place(&handle)
		// TODO(mygo 1.0): Dragged is gone: .OnPointer gets the moves of a press on the element (Kind ui.PointerMove, X and Y in its box) wherever the pointer goes; .Draggable(offset, ui.DraggableOptions{…}) moves it with a *ui.Signal[ui.Point]
		if dx, dy, ok := handle.Dragged(); ok && (dx != 0 || dy != 0) {
			v.dialog.resize(frame, h.edges, dx, dy, ww, wh, scale)
		}
	}
}

func (v *View) currentSection() Section {
	sec := v.state.Section()
	if sec == SectionAccounts && v.accounts.BuildBody == nil {
		return SectionAppearance
	}
	return sec
}
