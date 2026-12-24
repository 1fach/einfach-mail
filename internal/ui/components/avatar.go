package components

import (
	"hash/fnv"
	"strings"
	"unicode"

	"github.com/egoist/mygo/ui"

	s "github.com/egoist/mygo/style"

	"einfach-mail/internal/ui/theme"
)

// avatarInitialsSizes are the design's initials sizes by avatar size, at the
// usual text size.
var avatarInitialsSizes = map[float32]float32{22: 10, 28: 11, 32: 12, 40: 14, 64: 22}

// avatarInitialsRatio sizes the initials of an avatar the design has no size
// for.
const avatarInitialsRatio float32 = 0.35

// Avatar is a disc with the initials of label on one of the palette's four
// tones, picked from the label, so a name always has the same color. size is in
// pixels at the usual text size. Assistive technology sees an image named
// label.
func Avatar(label string, size float32) ui.Element {
	p := theme.Of()
	tone := p.Avatar[avatarTone(label)]
	box := theme.Length(size)
	return ui.Row().
		Role(ui.RoleImage).
		Label(label).
		Style(
			s.Width(box), s.Height(box), s.NoShrink(true), s.Radius(theme.RadiusPill),
			s.Align(s.Center), s.Justify(s.Center),
			s.Background(tone.Fill), s.BorderWidth(1), s.BorderColor(p.Divider),
		).
		Children(func() {
			ui.Text(avatarInitials(label)).Style(
				s.SingleLine(true), s.FontSize(theme.Length(avatarInitialsSize(size))),
				s.FontWeight(s.Semibold), s.TextColor(tone.Ink),
			)
		})
}

func avatarInitialsSize(size float32) float32 {
	if px, ok := avatarInitialsSizes[size]; ok {
		return px
	}
	return size * avatarInitialsRatio
}

func avatarTone(label string) int {
	h := fnv.New32a()
	_, _ = h.Write([]byte(strings.ToLower(label)))
	return int(h.Sum32() % uint32(theme.AvatarToneCount))
}

// avatarInitials is the first letter of the first and of the last word of
// label, or "?" for none.
func avatarInitials(label string) string {
	var first, last rune
	inWord := false
	for _, r := range label {
		letter := unicode.IsLetter(r) || unicode.IsDigit(r)
		if letter && !inWord {
			if first == 0 {
				first = unicode.ToUpper(r)
			} else {
				last = unicode.ToUpper(r)
			}
		}
		inWord = letter
	}
	switch {
	case first == 0:
		return "?"
	case last == 0:
		return string(first)
	}
	return string([]rune{first, last})
}
