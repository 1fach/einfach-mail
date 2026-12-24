package components

import (
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	s "github.com/egoist/mygo/style"

	"einfach-mail/internal/ui/icons"
	"einfach-mail/internal/ui/theme"
)

const (
	recipientChipHeight    float32 = 28
	recipientChipAvatar    float32 = 22
	recipientChipRemove    float32 = 20
	recipientInputMinWidth float32 = 64
)

// recipientChip is one address entered. key tells equal addresses apart.
type recipientChip struct {
	key     string
	address string
}

// recipientChips shows the text of Value as chips and a tail. The chips are
// the leading addresses that are complete and Valid, and the tail is the rest,
// as typed. Value is joined from both, so nothing the user typed is dropped and
// a lone address stays one bare address.
type recipientChips struct {
	spec  RecipientInputSpec
	chips *ui.Signal[[]string]
	tail  *ui.Signal[string]
	// input is the tail's input, whose caret says where the user is editing.
	// It is nil until the row is built.
	input *ui.TextInputElement
}

func (r *recipientChips) valid(token string) bool {
	return r.spec.Valid == nil || r.spec.Valid(token)
}

// splitRecipients takes the leading tokens of text that end in a delimiter and
// are valid. The first token that is not, and everything after it, is the rest.
func splitRecipients(text string, valid func(string) bool) (chips []string, rest string) {
	for {
		i := strings.IndexAny(text, recipientDelimiters)
		if i < 0 {
			return chips, strings.TrimLeft(text, " \t")
		}
		if token := strings.TrimSpace(text[:i]); token != "" {
			if !valid(token) {
				return chips, strings.TrimLeft(text, " \t")
			}
			chips = append(chips, token)
		}
		text = text[i+1:]
	}
}

// joinRecipientText is the text of Value for chips and a tail.
func joinRecipientText(chips []string, tail string) string {
	text := strings.Join(chips, ", ")
	switch {
	case tail == "":
		return text
	case text == "":
		return tail
	}
	return text + ", " + tail
}

// loadText splits text that was not typed here, as a draft's recipients: an
// address with no delimiter after it is complete too.
func (r *recipientChips) loadText(text string) (chips []string, tail string) {
	chips, tail = splitRecipients(text, r.valid)
	if token := strings.TrimSpace(tail); token != "" && !strings.ContainsAny(token, recipientDelimiters) && r.valid(token) {
		return append(chips, token), ""
	}
	return chips, tail
}

func (r *recipientChips) text() string { return joinRecipientText(r.chips.Peek(), r.tail.Peek()) }

func (r *recipientChips) writeValue() {
	if text := r.text(); r.spec.Value.Peek() != text {
		r.spec.Value.Set(text)
	}
}

// setTail makes text the tail with the caret after it. The code shortens or
// replaces the tail when it makes chips and when it loads text from outside,
// and a caret left at its old offset would fall inside what is now another
// address, so the next key would land there. The signal is set, not the input's
// text with ReplaceText, because that makes a step of undo of its own: Ctrl+Z
// would bring back the text that is a chip by now, and chip it again. A value
// the app sets joins the last edit in the history instead, and undo takes both
// back. The caret is set after the signal: the input has not taken the new text
// yet, so the offset is kept within the old one, which is never shorter than
// the new one when the tail is cut, and the input keeps it within the new text
// when it takes it. A longer text from outside, set while the field has the
// focus with the caret inside, keeps that caret clamped to the old text, since
// the input takes the new text after this returns and nothing says when. Before
// the row is built there is no caret.
func (r *recipientChips) setTail(text string) {
	r.tail.Set(text)
	if r.input != nil {
		end := utf8.RuneCountInString(text)
		r.input.SetTextSelection(end, end)
	}
}

// follow brings chips and tail back in line with Value when it was set from
// outside, as by loading a draft.
func (r *recipientChips) follow(text string) {
	if text == r.text() {
		return
	}
	chips, tail := r.loadText(text)
	r.chips.Set(chips)
	r.setTail(tail)
}

// editingInside tells whether the user has the caret inside the tail, or part
// of it selected, rather than after its last character. Typing a delimiter,
// pasting and choosing a suggestion at the end of the tail leave the caret
// there, and an edit of an earlier address leaves it inside, so the caret tells
// them apart without MyGo saying which keys made the change. A paste inside the
// tail is text like any other edit there, and stays text with the caret after
// it, since chipping part of it would leave the caret inside another address.
func (r *recipientChips) editingInside(tail string) bool {
	if r.input == nil {
		return false
	}
	if r.input.Composing() {
		return true
	}
	start, end := r.input.TextSelection()
	return start != end || end < utf8.RuneCountInString(tail)
}

// typed moves the addresses the user completed from the tail into chips, unless
// the caret is inside the tail. Chipping then would shorten the text before the
// caret, and the keys that follow would land inside the next address. Those
// addresses wait for Enter, for the focus to leave, or for the caret to get to
// the end and a delimiter to be typed there.
func (r *recipientChips) typed(tail string) {
	if !r.editingInside(tail) {
		chips, rest := splitRecipients(tail, r.valid)
		if len(chips) > 0 {
			r.chips.Set(append(slices.Clone(r.chips.Peek()), chips...))
		}
		if rest != tail {
			r.setTail(rest)
		}
	}
	r.writeValue()
}

// commit makes the addresses of the tail chips, as Enter and leaving the field
// do: every leading address that is valid, the last one with no delimiter after
// it too.
func (r *recipientChips) commit() {
	tail := r.tail.Peek()
	chips, rest := r.loadText(tail)
	if len(chips) == 0 {
		return
	}
	r.chips.Set(append(slices.Clone(r.chips.Peek()), chips...))
	r.setTail(rest)
	r.writeValue()
}

func (r *recipientChips) remove(index int) {
	chips := r.chips.Peek()
	if index < 0 || index >= len(chips) {
		return
	}
	r.chips.Set(slices.Delete(slices.Clone(chips), index, index+1))
	r.writeValue()
}

func (r *recipientChips) items() []recipientChip { return r.chipsOf(r.chips.Get()) }

// chipsOf keys each address by its place among equal ones, so a repeated
// address is two chips.
func (r *recipientChips) chipsOf(addresses []string) []recipientChip {
	seen := map[string]int{}
	items := make([]recipientChip, 0, len(addresses))
	for _, address := range addresses {
		seen[address]++
		items = append(items, recipientChip{key: r.spec.ID + "-chip-" + strconv.Itoa(seen[address]) + "-" + address, address: address})
	}
	return items
}

func (r *recipientChips) indexOf(chip recipientChip) int {
	return slices.IndexFunc(r.chipsOf(r.chips.Peek()), func(item recipientChip) bool { return item.key == chip.key })
}

// choices are the contacts that match what is typed, leaving out the chips.
func (r *recipientChips) choices() []recipientChoice {
	if get(r.spec.Disabled) {
		return nil
	}
	tail := r.tail.Get()
	matches := MatchRecipientSuggestions(joinRecipientText(r.chips.Get(), tail), get(r.spec.Suggestions), true, MaxRecipientSuggestions)
	choices := make([]recipientChoice, len(matches))
	for i, match := range matches {
		// The comma completes the address, so it turns into a chip as it is chosen.
		text := strings.TrimSpace(ApplyRecipientSuggestion(tail, match.Address, true)) + ","
		choices[i] = recipientChoice{suggestion: match, text: text}
	}
	return choices
}

// chipRecipientInput is the Inline, Multi look of [RecipientInput].
func chipRecipientInput(spec RecipientInputSpec) *ui.TextInputElement {
	r := &recipientChips{spec: spec}
	chips, tail := r.loadText(spec.Value.Peek())
	r.chips = ui.NewSignalFunc(chips, slices.Equal[[]string])
	r.tail = ui.NewSignal(tail)
	ui.Watch(spec.Value.Get, func(text, _ string) { r.follow(text) })
	ui.Watch(r.tail.Get, func(tail, _ string) { r.typed(tail) })

	var input *ui.TextInputElement
	ui.Row().Key(spec.ID+"-row").
		Style(s.Grow(1), s.MinWidth(0), s.Wrap(true), s.Align(s.Center), s.Gap(theme.SpaceS)).
		Children(func() {
			ui.For(r.items, func(chip recipientChip) string { return chip.key }, r.buildChip)
			input = recipientCombobox(spec, r.tail, r.choices, s.Of(
				s.Grow(1), s.MinWidth(theme.Length(recipientInputMinWidth)), s.Padding(0), s.BorderWidth(0), s.Background(s.Transparent),
			))
		})
	r.input = input
	input.OnFocusLeave(r.commit)
	input.OnSubmit(r.commit)
	input.OnTextKey(func(key ui.TextKey) bool {
		if key.Key != ui.KeyBackspace || key.Mods != 0 || get(spec.Disabled) {
			return false
		}
		start, end := input.TextSelection()
		chips := r.chips.Peek()
		if start != 0 || end != 0 || len(chips) == 0 {
			return false
		}
		r.remove(len(chips) - 1)
		return true
	})
	return input
}

func (r *recipientChips) buildChip(chip recipientChip) {
	p := theme.Of()
	label := func() string { return recipientChipLabel(chip.address, get(r.spec.Suggestions)) }
	height := theme.Length(recipientChipHeight)
	ui.Row().Key(chip.key).
		Role(ui.RoleGroup).
		Label(chip.address).
		Style(
			s.Height(height), s.NoShrink(true), s.MaxWidth(s.Percent(100)), s.Align(s.Center), s.Gap(6),
			s.Padding(0, theme.SpaceXS, 0, 3), s.Radius(theme.RadiusPill),
			s.Background(p.Card), s.BorderWidth(1), s.BorderColor(p.Divider),
		).
		Children(func() {
			Avatar(recipientLocalPart(chip.address), recipientChipAvatar)
			ui.Text(label).Style(s.SingleLine(true), s.MinWidth(0), s.FontSize(theme.Label), s.FontWeight(s.Medium), s.TextColor(p.Text))
			size := theme.Length(recipientChipRemove)
			ui.ButtonBase().Key(chip.key+"-remove").
				Label("Remove "+chip.address).
				Tooltip("Remove").
				Disabled(orZero(r.spec.Disabled)).
				OnClick(func() { r.remove(r.indexOf(chip)) }).
				Style(
					s.Width(size), s.Height(size), s.NoShrink(true), s.Padding(0), s.Radius(theme.RadiusPill),
					s.TextColor(p.TextSubtle), s.Hover(s.Background(p.ListHover), s.TextColor(p.Text)),
					s.Pressed(s.Background(p.Active)),
					s.Disabled(s.TextColor(p.TextDisabled)),
				).
				Children(func() {
					ui.Icon(icons.Close).Style(s.FontSize(theme.Length(theme.IconXS)), s.Margin(0, s.AutoMargin))
				})
		})
}

// recipientChipLabel is the contact's name when there is one, else the address.
func recipientChipLabel(address string, contacts []RecipientSuggestion) string {
	for _, contact := range contacts {
		if contact.DisplayName != "" && strings.EqualFold(contact.Address, address) {
			return contact.DisplayName
		}
	}
	return address
}

// recipientLocalPart is the address before the @, which the avatar takes its
// initials and color from.
func recipientLocalPart(address string) string {
	local, _, _ := strings.Cut(address, "@")
	return strings.NewReplacer(".", " ", "_", " ", "-", " ").Replace(local)
}
