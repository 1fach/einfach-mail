package mail

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	appmail "einfach-mail/internal/application/mail"
	"einfach-mail/internal/ui/icons"
	"einfach-mail/internal/ui/theme"
)

// Sizes of the link field at the usual text size: the design's 456 by 45.
const (
	linkFieldWidth  float32 = 456
	linkFieldHeight float32 = 45
	// linkErrorGap is the room between the field and its error.
	linkErrorGap float32 = 4
)

const linkRefused = "Links must start with https:// or mailto:."

func (cs *composerState) toggleLink() {
	if cs.linkOpen {
		cs.closeLink()
		return
	}
	cs.openLink()
}

func (cs *composerState) openLink() {
	cs.linkURL.Set(cs.doc.Formatting().Link)
	cs.linkErr = ""
	cs.linkOpen = true
}

// applyLink links only to an address a recipient may open: https with a host
// and no user information, or mailto.
func (cs *composerState) applyLink() {
	link, ok := appmail.AllowedExternalMessageURL(cs.linkURL.Peek())
	if !ok {
		cs.linkErr = linkRefused
		return
	}
	cs.doc.SetLink(link.URL())
	cs.closeLink()
}

func (cs *composerState) removeLink() {
	cs.doc.SetLink("")
	cs.closeLink()
}

// buildLinkField is the field that edits the link at the caret. It floats where
// the popup would, opaque, takes the keyboard when it opens, applies on Enter
// and gives the keyboard back to the message when it closes.
func (b *composerBody) buildLinkField() {
	v, cs := b.v, b.cs
	// Whatever closes the field gives the keyboard back to the message.
	done := func(change func()) func() {
		return v.act(func() {
			change()
			if !cs.linkOpen {
				b.editor.Focus()
			}
		})
	}
	apply, remove := done(cs.applyLink), done(cs.removeLink)
	closeField := done(cs.closeLink)
	b.v.show(func() bool { return cs.linkOpen && v.richTextAvailable() }, func() {
		p := theme.Of()
		ui.Row().Key(fmt.Sprintf("mail-link-field-%d", cs.session)).Role(ui.RoleGroup).Label("Link editor").
			Style(
				s.Position(s.Absolute),
				s.Left(func() float32 { return b.geom.Get().link.x }),
				s.Top(func() float32 { return b.geom.Get().link.y }),
				s.Width(func() float32 { return b.geom.Get().linkWidth }),
				s.Height(theme.Length(linkFieldHeight)), s.Align(s.Center), s.Gap(theme.SpaceXS), s.Padding(0, theme.SpaceS),
				s.Radius(theme.RadiusL), s.Background(p.Glass.Pill.Over(p.Card)), s.BorderWidth(1), s.BorderColor(p.Glass.PillRim),
				s.Shadow(s.BoxShadow{Y: 2, Blur: 8, Color: p.ShadowAmbient}),
			).
			OnKey(func(k ui.KeyEvent) bool {
				if k.Key != ui.KeyEscape {
					return false
				}
				closeField()
				return true
			}).
			Children(func() {
				ui.Icon(icons.Link).Style(s.FontSize(theme.Length(theme.IconS)), s.TextColor(p.TextMuted), s.NoShrink(true))
				b.buildLinkInput(apply)
				ui.Show(func() bool { return cs.doc.Formatting().Link != "" }, func() {
					ui.Button("Remove").Key(fmt.Sprintf("mail-rich-link-remove-%d", cs.session)).
						Disabled(b.disabled).
						OnClick(remove)
				})
				ui.PrimaryButton("Apply").Key(fmt.Sprintf("mail-rich-link-apply-%d", cs.session)).
					Disabled(b.disabled).
					OnClick(apply)
				b.buildLinkError()
			})
	})
}

func (b *composerBody) buildLinkInput(apply func()) {
	v, cs := b.v, b.cs
	input := ui.TextInput(cs.linkURL).
		Placeholder("https://example.com").
		OnSubmit(apply).
		Key(fmt.Sprintf("mail-rich-link-input-%d", cs.session)).
		Label("Link address").
		Invalid(live(v, func() bool { return cs.linkErr != "" })).
		Style(s.Grow(1), s.MinWidth(0)).
		Disabled(b.disabled)
	if v.composerMayFocus() {
		input.AutoFocus()
	}
}

// buildLinkError says why an address was refused, on the side of the field
// away from the text.
func (b *composerBody) buildLinkError() {
	v, cs := b.v, b.cs
	off := func() float32 { return theme.Scaled(linkFieldHeight) + linkErrorGap }
	for _, above := range []bool{true, false} {
		v.show(func() bool {
			return cs.linkErr != "" && (b.geom.Get().link.side == popupAbove) == above
		}, func() {
			look := s.Of(s.Position(s.Absolute), s.Left(theme.SpaceS), s.Width(func() float32 { return b.geom.Get().linkWidth }))
			if above {
				look = s.Of(look, s.Bottom(off))
			} else {
				look = s.Of(look, s.Top(off))
			}
			ui.Text(live(v, func() string { return cs.linkErr })).
				Style(look, s.FontSize(theme.Caption), s.TextColor(theme.Of().Danger.Base)).
				Role(ui.RoleAlert)
		})
	}
}
