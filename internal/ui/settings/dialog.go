package settings

import (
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
func (v *View) BuildDialog(c *ui.Context, s DialogSpec) {
	p := theme.Of(c)
	ww, wh := c.Size()
	scale := theme.Scale(c)
	// The dialog lives below the title bar. Its frame is kept relative to the
	// backdrop, which starts at the inset; Frame reports it in window
	// coordinates.
	v.top = min(max(s.TopInset, 0), wh)
	frame := v.dialog.fit(ww, wh-v.top, scale)
	v.frame = rect{frame.x, frame.y + v.top, frame.w, frame.h}

	ui.Overlay(c, func() {
		backdrop := ui.Row(c.Key("settings-backdrop")).
			Absolute().
			Top(v.top).Left(0).Right(0).Bottom(0).
			Background(p.Overlay).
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
			scrim := ui.Box(c.Key("settings-scrim")).Absolute().Top(0).Left(0).Right(0).Bottom(0)
			v.buildDialogPanel(c, p, s, frame, scale)
			if s.CanClose && (scrim.Clicked() || backdrop.OverlayShortcut(0, ui.KeyEscape)) && s.OnClose != nil {
				s.OnClose()
			}
		})
	})
}

func (v *View) buildDialogPanel(c *ui.Context, p theme.Palette, s DialogSpec, frame rect, scale float32) ui.Element {
	split := frame.w >= dialogSplitWidth*scale
	panel := ui.Column(c.Key("settings-dialog")).
		Absolute().
		Left(frame.x).Top(frame.y).
		Size(frame.w, frame.h).
		Background(p.Card).
		Border(1, p.HairlineStrong).
		Radius(theme.RadiusL).
		Shadow(0, 16, 48, 0, p.ShadowKey).
		Shadow(0, 4, 12, 0, p.ShadowAmbient).
		Role(ui.RoleDialog).
		Label("Settings").
		Clip()
	panel.Children(func() {
		ui.Row(c.Key("settings-body")).Grow(1).MinHeight(0).AlignItems(ui.Stretch).Children(func() {
			if split {
				v.buildDialogSidebar(c, p, frame, scale)
			}
			v.buildDialogPane(c, p, s, frame, scale, split)
		})
		v.buildResizeHandles(c, frame, scale)
	})
	return panel
}

// buildDialogSidebar is the 200 px list of sections, with its own header strip
// that moves the dialog.
func (v *View) buildDialogSidebar(c *ui.Context, p theme.Palette, frame rect, scale float32) {
	ui.Column(c.Key("settings-sections")).
		Width(theme.Scaled(c, dialogSidebarWidth)).
		Shrink(0).
		Background(p.Navigation).
		BorderWidth(0, 1, 0, 0).
		BorderColor(p.Divider).
		Role(ui.RoleGroup).
		Label("Settings sections").
		Children(func() {
			header := ui.Row(c.Key("settings-sidebar-header")).
				Height(theme.Scaled(c, dialogHeaderHeight)).
				Shrink(0).
				AlignItems(ui.Center).
				PaddingX(theme.SpaceL).
				Cursor(ui.CursorMove)
			header.Children(func() {
				ui.Text(c, "Settings").Bold().FontSize(theme.BodyLarge(c)).TextColor(p.Text).SingleLine()
			})
			v.dragFrom(c, header, frame, scale)
			ui.Column(c.Key("settings-section-list")).
				Padding(0, theme.SpaceS, theme.SpaceS).
				Gap(theme.SpaceXXS).
				Children(func() {
					for _, sec := range v.sections() {
						target := sec
						components.NavItem(c, components.NavItemSpec{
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
func (v *View) buildDialogPane(c *ui.Context, p theme.Palette, s DialogSpec, frame rect, scale float32, split bool) {
	sec := v.currentSection()
	ui.Column(c.Key("settings-pane")).Grow(1).MinWidth(0).Children(func() {
		header := ui.Row(c.Key("settings-pane-header")).
			Height(theme.Scaled(c, dialogHeaderHeight)).
			Shrink(0).
			AlignItems(ui.Center).
			Gap(theme.SpaceM).
			PaddingStart(theme.SpaceXL).
			PaddingEnd(theme.SpaceM).
			Cursor(ui.CursorMove)
		header.Children(func() {
			ui.Text(c, sec.Title()).
				Role(ui.RoleHeading).
				Level(2).
				Bold().
				FontSize(theme.Subhead(c)).
				TextColor(p.Text).
				SingleLine().
				Grow(1).
				MinWidth(0)
			v.buildCloseButton(c, p, s)
		})
		v.dragFrom(c, header, frame, scale)
		if !split {
			v.buildSectionStrip(c, p)
		}
		ui.Scroll(c.Key("settings-scroll")).Grow(1).Basis(0).MinHeight(0).Children(func() {
			ui.Column(c.Key(sectionPageID(sec))).
				Padding(theme.SpaceXS, theme.SpaceXL, theme.SpaceXL).
				Gap(theme.SpaceL).
				Children(func() { v.buildSection(c, sec) })
		})
	})
}

func (v *View) buildCloseButton(c *ui.Context, p theme.Palette, s DialogSpec) {
	size := theme.Scaled(c, theme.ControlHeight)
	btn := ui.ButtonBase(c.Key("settings-close")).
		Label("Close settings").
		Tooltip("Close settings").
		Size(size, size).
		Shrink(0).
		Padding(0).
		Radius(theme.RadiusPill).
		Disabled(!s.CanClose)
	glyph := p.TextMuted
	switch {
	case !s.CanClose:
		glyph = p.TextDisabled
	case btn.Pressed():
		btn.Background(p.Active)
		glyph = p.Text
	case btn.Hovered():
		btn.Background(p.ListHover)
		glyph = p.Text
	default:
		btn.Background(p.ListHover)
	}
	if s.CanClose && s.OnClose != nil {
		btn.OnClick(s.OnClose)
	}
	btn.Children(func() {
		ui.Icon(c, icons.Close).FontSize(theme.Scaled(c, 16)).TextColor(glyph).Margin(0, ui.Auto)
	})
}

// buildSectionStrip is the row of sections a narrow dialog shows in place of
// the section list.
func (v *View) buildSectionStrip(c *ui.Context, p theme.Palette) {
	ui.Row(c.Key("settings-compact-sections")).
		Role(ui.RoleTabList).
		Label("Settings sections").
		Wrap().
		Gap(theme.SpaceS).
		PaddingX(theme.SpaceXL).
		PaddingBottom(theme.SpaceS).
		Children(func() {
			for _, sec := range v.sections() {
				target := sec
				selected := v.state.Section() == target
				btn := ui.ButtonBase(c.Key(sectionNavID(target)+"-compact")).
					Role(ui.RoleTab).
					Label(target.Title()).
					AccessSelected(selected).
					Padding(theme.SpaceXS, theme.SpaceM).
					Radius(theme.RadiusControl).
					Border(1, p.Divider)
				if selected {
					btn.Background(p.ListActive).BorderColor(p.Primary)
				} else if btn.Hovered() {
					btn.Background(p.ListHover)
				}
				btn.OnClick(func() { v.state.SetSection(target) })
				btn.Children(func() {
					label := ui.Text(c, target.Title()).FontSize(theme.Body(c))
					if selected {
						label.Bold()
					}
				})
			}
		})
}

// dragFrom makes header move the dialog while the pointer drags it.
func (v *View) dragFrom(c *ui.Context, header ui.Element, frame rect, scale float32) {
	ww, wh := c.Size()
	wh -= v.top
	if dx, dy, ok := header.Dragged(); ok && (dx != 0 || dy != 0) {
		v.dialog.move(frame, dx, dy, ww, wh, scale)
	}
}

// buildResizeHandles puts a thin handle on each edge and a larger one on each
// corner. The corner handles come last, so they sit over the edges' ends.
func (v *View) buildResizeHandles(c *ui.Context, frame rect, scale float32) {
	ww, wh := c.Size()
	wh -= v.top
	edge, corner := dialogEdge, dialogCorner
	handles := []struct {
		key    string
		edges  resizeEdges
		cursor ui.Cursor
		place  func(*ui.Element)
	}{
		{"resize-left", resizeEdges{left: true}, ui.CursorResizeEW, func(e *ui.Element) {
			e.Left(0).Top(corner).Bottom(corner).Width(edge)
		}},
		{"resize-right", resizeEdges{right: true}, ui.CursorResizeEW, func(e *ui.Element) {
			e.Right(0).Top(corner).Bottom(corner).Width(edge)
		}},
		{"resize-top", resizeEdges{top: true}, ui.CursorResizeNS, func(e *ui.Element) {
			e.Top(0).Left(corner).Right(corner).Height(edge)
		}},
		{"resize-bottom", resizeEdges{bottom: true}, ui.CursorResizeNS, func(e *ui.Element) {
			e.Bottom(0).Left(corner).Right(corner).Height(edge)
		}},
		{"resize-top-left", resizeEdges{top: true, left: true}, ui.CursorResizeNWSE, func(e *ui.Element) {
			e.Top(0).Left(0).Size(corner, corner)
		}},
		{"resize-top-right", resizeEdges{top: true, right: true}, ui.CursorResizeNESW, func(e *ui.Element) {
			e.Top(0).Right(0).Size(corner, corner)
		}},
		{"resize-bottom-left", resizeEdges{bottom: true, left: true}, ui.CursorResizeNESW, func(e *ui.Element) {
			e.Bottom(0).Left(0).Size(corner, corner)
		}},
		{"resize-bottom-right", resizeEdges{bottom: true, right: true}, ui.CursorResizeNWSE, func(e *ui.Element) {
			e.Bottom(0).Right(0).Size(corner, corner)
		}},
	}
	for _, h := range handles {
		handle := ui.Box(c.Key(h.key)).Absolute().Cursor(h.cursor)
		h.place(&handle)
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
