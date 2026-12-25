package components

import (
	"github.com/egoist/mygo/ui"

	s "github.com/egoist/mygo/style"

	"einfach-mail/internal/ui/theme"
)

// Modal metrics in device-independent pixels at the usual text size.
const (
	// ModalMinWidth and ModalMinHeight are the least size the user resizes a
	// panel to. A smaller window holds the panel at the window's size.
	ModalMinWidth  float32 = 480
	ModalMinHeight float32 = 360
	modalMargin    float32 = 16
	modalEdge      float32 = 6
	modalCorner    float32 = 14
)

type modalRect struct{ x, y, w, h float32 }

func (r modalRect) right() float32  { return r.x + r.w }
func (r modalRect) bottom() float32 { return r.y + r.h }

// ModalFrame keeps where the user moved or resized a modal panel, across its
// showings. Until then the panel is centered on the whole window at its
// natural size, and it is always clamped into the room below the title bar.
type ModalFrame struct {
	placed     bool
	x, y, w, h float32
	rev        Revision
	shown      modalRect
}

// Bounds is the panel's last rectangle in window coordinates.
func (f *ModalFrame) Bounds() (x, y, w, h float32) {
	return f.shown.x, f.shown.y, f.shown.w, f.shown.h
}

// fit places the panel in a room of ww by wh that starts inset below the top of
// the window. Its y is relative to the room.
func (f *ModalFrame) fit(natural ui.Size, ww, wh, inset, scale float32) modalRect {
	minW, minH := min(ModalMinWidth*scale, ww), min(ModalMinHeight*scale, wh)
	if !f.placed {
		w := clampModal(natural.Width, minW, max(ww-2*modalMargin, minW))
		h := clampModal(natural.Height, minH, max(wh-2*modalMargin, minH))
		// Centered on the whole window. A window too small to clear the title
		// bar keeps the panel in the room, so the caption buttons stay free.
		return modalRect{(ww - w) / 2, clampModal((wh-inset-h)/2, 0, wh-h), w, h}
	}
	w, h := clampModal(f.w, minW, ww), clampModal(f.h, minH, wh)
	return modalRect{clampModal(f.x, 0, ww-w), clampModal(f.y, 0, wh-h), w, h}
}

func (f *ModalFrame) set(r modalRect) {
	f.placed, f.x, f.y, f.w, f.h = true, r.x, r.y, r.w, r.h
}

func (f *ModalFrame) move(from modalRect, dx, dy, ww, wh float32) {
	r := from
	r.x, r.y = r.x+dx, r.y+dy
	f.set(modalRect{clampModal(r.x, 0, ww-r.w), clampModal(r.y, 0, wh-r.h), r.w, r.h})
}

type modalEdges struct{ left, right, top, bottom bool }

func (f *ModalFrame) resize(from modalRect, e modalEdges, dx, dy, ww, wh, scale float32) {
	minW, minH := min(ModalMinWidth*scale, ww), min(ModalMinHeight*scale, wh)
	left, right, top, bottom := from.x, from.right(), from.y, from.bottom()
	if e.left {
		left = clampModal(left+dx, 0, right-minW)
	}
	if e.right {
		right = clampModal(right+dx, left+minW, ww)
	}
	if e.top {
		top = clampModal(top+dy, 0, bottom-minH)
	}
	if e.bottom {
		bottom = clampModal(bottom+dy, top+minH, wh)
	}
	f.set(modalRect{left, top, right - left, bottom - top})
}

func clampModal(v, lo, hi float32) float32 {
	if hi < lo {
		hi = lo
	}
	return min(max(v, lo), hi)
}

// modalScrim dims the window as the panel comes and fades it as the panel goes.
var modalScrim = theme.OpenClose(ui.Transition{Colors: true})

type ModalShortcut struct {
	Mods ui.Modifiers
	Key  ui.Key
	Run  func()
}

type ModalSpec struct {
	// ID prefixes the keys of the backdrop, the scrim, the panel and the title
	// bar copy.
	ID    string
	Label string
	// Width and Height are the natural size, which a small window shrinks.
	Width, Height float32
	// CanClose is followed. Nil means the panel can always close.
	CanClose func() bool
	// OnClose runs only while CanClose is true.
	OnClose func()
	// Shortcuts are the window's shortcuts. A modal panel keeps the keyboard,
	// so it passes them on while it shows.
	Shortcuts []ModalShortcut
	// TopInset is the height in pixels of the window's own title bar, and is
	// followed. Nil means no title bar.
	TopInset func() float32
	// TitleBar builds the window's title bar again in the TopInset, as a modal
	// takes the pointer of the whole window and would cut off the caption
	// buttons and drag area. It must look like the bar it covers and bind no
	// focus target that bar binds. It is required with a TopInset.
	TitleBar func()
	Content  func(panel ModalPanel)
}

func (spec ModalSpec) canClose() bool { return spec.CanClose == nil || spec.CanClose() }

func (spec ModalSpec) close() {
	if spec.canClose() && spec.OnClose != nil {
		spec.OnClose()
	}
}

// ModalPanel is what a modal's content uses of its frame.
type ModalPanel struct {
	frame *ModalFrame
	spec  ModalSpec
	room  modalRoom
	rect  *ui.Memo[modalRect]
}

// Width follows the panel's width, for a layout that changes with it.
func (p ModalPanel) Width() float32 { return p.rect.Get().w }

// CanClose follows the spec's CanClose.
func (p ModalPanel) CanClose() bool { return p.spec.canClose() }

// Close closes the panel when it can close.
func (p ModalPanel) Close() { p.spec.close() }

// DragFrom makes a press and drag on el move the panel. Give el the move
// cursor in its style.
func (p ModalPanel) DragFrom(el ui.Element) {
	onModalDrag(el, func(dx, dy float32) {
		ww, wh, _ := p.room.area()
		p.frame.move(p.frame.place(p.spec, p.room), dx, dy, ww, wh)
		p.frame.rev.Bump()
	})
}

type modalRoom struct {
	window ui.Reader[ui.Size]
	inset  func() float32
}

func (r modalRoom) area() (width, height, top float32) {
	size := r.window.Get()
	if r.inset != nil {
		top = min(max(r.inset(), 0), size.Height)
	}
	return size.Width, size.Height - top, top
}

// place returns the panel's rectangle relative to the room's top.
func (f *ModalFrame) place(spec ModalSpec, room modalRoom) modalRect {
	f.rev.Follow()
	ww, wh, top := room.area()
	return f.fit(ui.Size{Width: spec.Width, Height: spec.Height}, ww, wh, top, theme.Scale())
}

// Modal shows a panel the user moves by its DragFrom elements and resizes by
// its edges, over a scrim that leaves the window's title bar usable. Call it
// inside the ui.Show that says the modal is open.
func Modal(frame *ModalFrame, spec ModalSpec) {
	p := theme.Of()
	room := modalRoom{window: ui.Current().Size(), inset: spec.TopInset}
	rect := ui.NewMemo(func() modalRect { return frame.place(spec, room) })
	top := ui.NewMemo(func() float32 {
		_, _, top := room.area()
		return top
	})
	ui.Watch(func() modalRect {
		r := rect.Get()
		r.y += top.Get()
		return r
	}, func(r, _ modalRect) { frame.shown = r })

	ui.Overlay(func() {
		// The scrim is a layer of its own below the panel's, since only the root
		// of an overlay comes and goes with a transition, and it dims while the
		// panel fades and rises. A press on the bare part of the panel's layer
		// reaches it, as the pointer goes through where no handler takes it. It is
		// no part of the panel's layer, so a click on anything above it, such as a
		// nested modal or a toast, is not a click on the scrim.
		ui.Box().Key(spec.ID+"-scrim").
			Style(
				s.Position(s.Absolute), s.Top(func() float32 { return top.Get() }),
				s.Left(0), s.Right(0), s.Bottom(0), s.Background(p.Overlay),
				ui.Animate(modalScrim), s.Enter(s.Background(s.Transparent)), s.Exit(s.Background(s.Transparent)),
			).
			OnClick(spec.close)
		backdrop := ui.Row().Key(spec.ID+"-backdrop").
			Style(
				s.Position(s.Absolute), s.Top(func() float32 { return top.Get() }),
				s.Left(0), s.Right(0), s.Bottom(0), DialogMotion(),
			).
			Modal().
			OverlayShortcut(0, ui.KeyEscape, spec.close)
		for _, sc := range spec.Shortcuts {
			if sc.Run != nil {
				backdrop.OverlayShortcut(sc.Mods, sc.Key, sc.Run)
			}
		}
		backdrop.Children(func() {
			buildModalPanel(ModalPanel{frame: frame, spec: spec, room: room, rect: rect})
		})
		if spec.TitleBar != nil {
			ui.Column().Key(spec.ID+"-title-bar").
				Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0)).
				Children(spec.TitleBar)
		}
	})
}

func buildModalPanel(panel ModalPanel) {
	p := theme.Of()
	rect := panel.rect
	ui.Column().Key(panel.spec.ID+"-dialog").
		Style(
			s.Position(s.Absolute),
			s.Left(func() float32 { return rect.Get().x }),
			s.Top(func() float32 { return rect.Get().y }),
			s.Width(func() float32 { return rect.Get().w }),
			s.Height(func() float32 { return rect.Get().h }),
			s.Background(p.Glass.Modal), s.BorderWidth(1), s.BorderColor(p.HairlineStrong), s.Radius(theme.RadiusL),
			s.Shadow(
				s.BoxShadow{Y: 12, Blur: 32, Color: p.ShadowKey},
				s.BoxShadow{Y: 2, Blur: 8, Color: p.ShadowAmbient},
			),
			s.Overflow(s.Clip),
		).
		Role(ui.RoleDialog).
		Label(panel.spec.Label).
		// An element takes the pointer only with a handler: without one, a
		// press on a bare part of the panel reaches the scrim behind it.
		OnHover(func(bool) {}).
		Children(func() {
			panel.spec.Content(panel)
			buildModalResizeHandles(panel)
		})
}

func onModalDrag(el ui.Element, step func(dx, dy float32)) {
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

type modalResizeHandle struct {
	key    string
	edges  modalEdges
	cursor s.CursorShape
	place  s.Attr
}

// The corner handles come last, so they sit over the edges' ends.
var modalResizeHandles = []modalResizeHandle{
	{"resize-left", modalEdges{left: true}, s.CursorResizeEW,
		s.Of(s.Left(0), s.Top(modalCorner), s.Bottom(modalCorner), s.Width(modalEdge))},
	{"resize-right", modalEdges{right: true}, s.CursorResizeEW,
		s.Of(s.Right(0), s.Top(modalCorner), s.Bottom(modalCorner), s.Width(modalEdge))},
	{"resize-top", modalEdges{top: true}, s.CursorResizeNS,
		s.Of(s.Top(0), s.Left(modalCorner), s.Right(modalCorner), s.Height(modalEdge))},
	{"resize-bottom", modalEdges{bottom: true}, s.CursorResizeNS,
		s.Of(s.Bottom(0), s.Left(modalCorner), s.Right(modalCorner), s.Height(modalEdge))},
	{"resize-top-left", modalEdges{top: true, left: true}, s.CursorResizeNWSE,
		s.Of(s.Top(0), s.Left(0), s.Width(modalCorner), s.Height(modalCorner))},
	{"resize-top-right", modalEdges{top: true, right: true}, s.CursorResizeNESW,
		s.Of(s.Top(0), s.Right(0), s.Width(modalCorner), s.Height(modalCorner))},
	{"resize-bottom-left", modalEdges{bottom: true, left: true}, s.CursorResizeNESW,
		s.Of(s.Bottom(0), s.Left(0), s.Width(modalCorner), s.Height(modalCorner))},
	{"resize-bottom-right", modalEdges{bottom: true, right: true}, s.CursorResizeNWSE,
		s.Of(s.Bottom(0), s.Right(0), s.Width(modalCorner), s.Height(modalCorner))},
}

func buildModalResizeHandles(panel ModalPanel) {
	for _, h := range modalResizeHandles {
		handle := ui.Box().Key(h.key).Style(s.Position(s.Absolute), s.Cursor(h.cursor), h.place)
		onModalDrag(handle, func(dx, dy float32) {
			ww, wh, _ := panel.room.area()
			panel.frame.resize(panel.frame.place(panel.spec, panel.room), h.edges, dx, dy, ww, wh, theme.Scale())
			panel.frame.rev.Bump()
		})
	}
}
