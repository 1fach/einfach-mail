package mail

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/icons"
	"einfach-mail/internal/ui/theme"
)

// Sizes of the popup in DIPs at the usual text size, which the placement
// reserves. The pill is six 32 px buttons and a rule before Link.
const (
	popupWidth  float32 = 214
	popupHeight float32 = 34
)

// popupAnnouncement is said once when the popup shows for a selection made with
// the keyboard, which is how it is told where Tab goes.
const popupAnnouncement = "Text formatting available. Press Tab to reach it."

// floatGeom is where the floating parts of the editor go.
type floatGeom struct {
	ok    bool
	popup popupSpot
	// link is where the link field goes and linkWidth how wide it is.
	link      popupSpot
	linkWidth float32
}

// followFocus feeds the signals that say where the keyboard is. They are made
// once the elements they follow exist.
func (b *composerBody) followFocus() {
	ui.Watch(func() bool { return b.area.FocusWithin() }, func(in, _ bool) {
		b.focusIn.Set(in)
		if !in {
			// The release of a key that was down as focus left never comes.
			b.cs.gate.keyUp()
		}
	})
	ui.Watch(func() bool { return b.popupEl.FocusWithin() }, func(in, _ bool) { b.popupFocus.Set(in) })
}

func (b *composerBody) dismissPopup() {
	anchor, caret := b.cs.doc.Selection()
	b.cs.gate.dismiss(anchor, caret)
}

// buildPopup is the short bar of text formats that floats against a selection
// that is finished. It never takes the focus or the selection: its buttons keep
// both in the editor, and Tab is the way into it.
func (b *composerBody) buildPopup() {
	v, cs, c := b.v, b.cs, b.c
	b.focusIn, b.popupFocus, b.nudge = ui.NewSignal(false), ui.NewSignal(false), ui.NewSignal(0)
	size := c.Size()
	b.geom = ui.NewMemo(func() floatGeom { return b.place(size) })
	b.visible = ui.NewMemo(live(v, func() bool { return b.popupVisible() }))
	// A resize is laid out after this ran, so place the parts once more then.
	ui.Watch(size.Get, func(ui.Size, ui.Size) { c.Post(func() { b.nudge.Set(b.nudge.Peek() + 1) }) })

	b.popupEl = components.GlassPillGroupWith(fmt.Sprintf("mail-format-popup-%d", cs.session), "Text formatting",
		components.GlassPillOptions{NoDividers: true, Compact: true, Opaque: true}, live(v, b.popupActions)).
		KeepFocus().
		Hidden(func() bool { return !b.visible.Get() }).
		Style(
			s.Position(s.Absolute),
			s.Left(func() float32 { return b.geom.Get().popup.x }),
			s.Top(func() float32 { return b.geom.Get().popup.y }),
		).
		OnKey(func(k ui.KeyEvent) bool {
			if k.Key != ui.KeyEscape {
				return false
			}
			b.dismissPopup()
			b.editor.Focus()
			return true
		})
	ui.Watch(b.visible.Get, func(now, was bool) {
		if now && !was && cs.gate.fromKey {
			c.Announce(popupAnnouncement)
		}
	})
}

// popupVisible is the gate of the popup: a selection, finished, in an editor
// that has the keyboard, which nothing else floats over.
func (b *composerBody) popupVisible() bool {
	v, cs := b.v, b.cs
	anchor, caret := cs.doc.Selection()
	if anchor == caret || cs.gate.isDismissed(anchor, caret) {
		return false
	}
	if !v.formattingOn() || b.disabled() || cs.linkOpen || cs.toolbarOpen || !b.focusIn.Get() || !cs.gate.settled() || !b.geom.Get().ok {
		return false
	}
	// A Shift that is held in the text means the next arrow extends the
	// selection again. In the popup it is Shift+Tab, which must not pull the
	// popup from under the keyboard.
	return b.popupFocus.Get() || b.c.Modifiers()&ui.Shift == 0
}

// place reads where the caret is and puts the popup against its line, outside
// the selection: below the end of a forward selection and above the start of a
// backward one.
func (b *composerBody) place(size ui.Reader[ui.Size]) floatGeom {
	b.cs.doc.Selection()
	b.cs.scroll.Y()
	b.nudge.Get()
	size.Get()
	w, h := theme.Scaled(popupWidth), theme.Scaled(popupHeight)
	lh := theme.Scaled(linkFieldHeight)
	type reading struct {
		caret         ui.Rect
		ok            bool
		width, height float32
		anchor, end   int
	}
	r := ui.Untrack(func() reading {
		caret, ok := b.cs.doc.CaretRect()
		anchor, end := b.cs.doc.Selection()
		var box ui.Rect
		if b.editor.Valid() {
			box = b.editor.LayoutBounds()
		}
		return reading{caret: caret, ok: ok, width: box.W, height: box.H, anchor: anchor, end: end}
	})
	if !r.ok {
		// No caret line to go by, as in an editor that was not laid out. The
		// link field still has to be reachable: it goes to the top of the page.
		r.caret = ui.Rect{}
	}
	area := popupArea{caretX: r.caret.X, caretY: r.caret.Y, caretH: r.caret.H, width: r.width, height: r.height}
	side := outsideSide(r.anchor, r.end)
	// The field is as wide as the design's, or as the window leaves it.
	lw := min(theme.Scaled(linkFieldWidth), max(r.width-2*popupInset, 0))
	return floatGeom{
		ok: r.ok, popup: placePopup(area, w, h, side),
		link: placePopup(area, lw, lh, side), linkWidth: lw,
	}
}

func (b *composerBody) popupActions() []components.GlassPillAction {
	cs := b.cs
	doc := cs.doc
	f := doc.Formatting()
	pill := func(id, label string, icon *ui.SVG, active bool, run func()) components.GlassPillAction {
		return components.GlassPillAction{
			ID: fmt.Sprintf("mail-format-%s-%d", id, cs.session), Label: label, Icon: icon, Active: active, Toggle: true,
			KeepFocus: true, OnClick: run,
		}
	}
	link := pill("link", "Link", icons.Link, f.Link != "" || cs.linkOpen, b.v.act(cs.toggleLink))
	link.DividerBefore = true
	return []components.GlassPillAction{
		pill("bold", "Bold", icons.TextBold, f.Bold == richtext.FormatOn, doc.ToggleBold),
		pill("italic", "Italic", icons.TextItalic, f.Italic == richtext.FormatOn, doc.ToggleItalic),
		pill("underline", "Underline", icons.TextUnderline, f.Underline == richtext.FormatOn, doc.ToggleUnderline),
		pill("strike", "Strikethrough", icons.TextStrikethrough, f.Strikethrough == richtext.FormatOn, doc.ToggleStrikethrough),
		pill("code", "Code", icons.Code, f.Code == richtext.FormatOn, doc.ToggleCode),
		link,
	}
}

// Sizes of the toolbar at the usual text size, which centers it on the text
// column.
const toolbarBottomGap float32 = 12

// buildToolbar is the toolbar behind Aa, floating over the foot of the page,
// centered on the text column. While it is open the popup stays away.
func (b *composerBody) buildToolbar() {
	v, cs := b.v, b.cs
	ui.Row().Key(fmt.Sprintf("mail-format-toolbar-row-%d", cs.session)).
		Hidden(live(v, func() bool { return !cs.toolbarOpen || !v.formattingOn() })).
		Style(
			s.Position(s.Absolute), s.Left(0), s.Right(0), s.Bottom(toolbarBottomGap),
			s.MaxWidth(composerColumnWidth+2*theme.SpaceXL), s.Padding(0, theme.SpaceXL), s.Justify(s.Center),
		).
		Children(func() {
			components.GlassPillGroupWith(fmt.Sprintf("mail-format-toolbar-%d", cs.session), "Text formatting",
				components.GlassPillOptions{NoDividers: true, Compact: true, Opaque: true}, live(v, b.toolbarActions)).
				KeepFocus().
				OnKey(func(k ui.KeyEvent) bool {
					if k.Key != ui.KeyEscape {
						return false
					}
					b.editor.Focus()
					return true
				})
		})
}

func (b *composerBody) toolbarActions() []components.GlassPillAction {
	cs, doc := b.cs, b.cs.doc
	f := doc.Formatting()
	off := b.disabled()
	pill := func(id, label string, icon *ui.SVG, active bool, run func()) components.GlassPillAction {
		return components.GlassPillAction{
			ID: fmt.Sprintf("mail-toolbar-%s-%d", id, cs.session), Label: label, Icon: icon, Active: active, Toggle: true,
			Disabled: off, KeepFocus: true, OnClick: run,
		}
	}
	heading := pill("heading", "Heading", icons.TextHeading, f.Paragraph.Heading == composerHeadingLevel, func() {
		if doc.Formatting().Paragraph.Heading == composerHeadingLevel {
			doc.SetHeading(0)
			return
		}
		doc.SetHeading(composerHeadingLevel)
	})
	heading.DividerBefore = true
	bullets := pill("bullets", "Bulleted list", icons.ListBullets, f.Paragraph.List == richtext.Bullets, func() { doc.ToggleList(richtext.Bullets) })
	link := pill("link", "Link", icons.Link, f.Link != "" || cs.linkOpen, b.v.act(cs.toggleLink))
	link.DividerBefore = true
	return []components.GlassPillAction{
		pill("bold", "Bold", icons.TextBold, f.Bold == richtext.FormatOn, doc.ToggleBold),
		pill("italic", "Italic", icons.TextItalic, f.Italic == richtext.FormatOn, doc.ToggleItalic),
		pill("underline", "Underline", icons.TextUnderline, f.Underline == richtext.FormatOn, doc.ToggleUnderline),
		pill("strike", "Strikethrough", icons.TextStrikethrough, f.Strikethrough == richtext.FormatOn, doc.ToggleStrikethrough),
		pill("code", "Code", icons.Code, f.Code == richtext.FormatOn, doc.ToggleCode),
		heading,
		bullets,
		pill("numbers", "Numbered list", icons.ListNumbers, f.Paragraph.List == richtext.Numbers, func() { doc.ToggleList(richtext.Numbers) }),
		pill("quote", "Quote", icons.Quotes, f.Paragraph.Quote, doc.ToggleQuote),
		link,
	}
}

// composerHeadingLevel is the level the Heading button makes: a message has
// one size of heading.
const composerHeadingLevel = 2

func (cs *composerState) toggleToolbar() { cs.toolbarOpen = !cs.toolbarOpen }

// buildFormatToggle is Aa in the footer, which opens and closes the toolbar. It
// shows only where the account can send formatting.
func (v *View) buildFormatToggle(cs *composerState) {
	p := theme.Of()
	size := theme.Length(theme.ControlHeight)
	v.show(v.formattingOn, func() {
		ui.ButtonBase().Key(fmt.Sprintf("mail-format-toggle-%d", cs.session)).
			// The name holds the text the button shows.
			Label("Aa formatting").
			Tooltip("Formatting").
			Checked(live(v, func() bool { return cs.toolbarOpen })).
			Disabled(live(v, v.composerFieldsDisabled)).
			OnClick(v.act(cs.toggleToolbar)).
			Style(
				s.Width(size), s.Height(size), s.NoShrink(true), s.Padding(0), s.Radius(theme.RadiusS),
				s.Align(s.Center), s.Justify(s.Center),
				s.TextColor(p.TextMuted), s.Hover(s.Background(p.ListHover), s.TextColor(p.Text)),
				s.Pressed(s.Background(p.Active)),
				s.Checked(s.Background(p.ListActive), s.TextColor(p.TextAccent)),
				s.Disabled(s.TextColor(p.TextDisabled)),
			).
			Children(func() {
				ui.Text("Aa").Style(s.FontSize(theme.Body), s.FontWeight(s.Medium))
			})
	})
}
