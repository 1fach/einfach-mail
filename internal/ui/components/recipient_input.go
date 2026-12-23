package components

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	s "github.com/egoist/mygo/style"

	"einfach-mail/internal/ui/theme"
)

// MaxRecipientSuggestions is how many suggestions RecipientInput lists at once.
const MaxRecipientSuggestions = 6

// recipientDelimiters separate the recipients typed in a multi-recipient field.
const recipientDelimiters = ",;"

// RecipientSuggestion is one address a RecipientInput can offer, with the name
// of the contact it belongs to, which may be empty.
type RecipientSuggestion struct {
	DisplayName string
	Address     string
}

// RecipientInputSpec describes a recipient field: a text input whose value is
// still whatever the user types, with the matching suggestions listed below it.
type RecipientInputSpec struct {
	// ID is the stable key of the input, unique among its siblings.
	ID string
	// Label names the field for assistive technology and the tests.
	Label       string
	Placeholder string
	// Value is the text of the field. Choosing a suggestion writes it.
	Value *ui.Signal[string]
	// Suggestions are the addresses to choose from.
	Suggestions func() []RecipientSuggestion
	// Multi lets the field hold several recipients separated by commas or
	// semicolons: a suggestion then replaces only the one being typed, and an
	// address already entered is not offered again.
	Multi     bool
	Disabled  func() bool
	AutoFocus bool
}

// MatchRecipientSuggestions returns up to limit suggestions for what is typed
// in a field whose whole text is value.
//
// The text to match is the whole trimmed value or, when multi is set, the
// trimmed part after the last comma or semicolon. Nothing matches an empty
// text, so a field the user has not typed in lists nothing, and nothing
// matches an address that is already complete. A suggestion matches when its
// address or display name contains the text, ignoring case, and those that
// start with it come first. With multi set, addresses entered before the part
// being typed are left out.
func MatchRecipientSuggestions(value string, suggestions []RecipientSuggestion, multi bool, limit int) []RecipientSuggestion {
	head, token := splitRecipientToken(value, multi)
	query := strings.ToLower(token)
	if query == "" || limit <= 0 {
		return nil
	}
	var entered []string
	if multi {
		entered = strings.FieldsFunc(head, isRecipientDelimiter)
	}
	var prefixed, contained []RecipientSuggestion
	for _, s := range suggestions {
		if slices.ContainsFunc(entered, func(e string) bool { return strings.EqualFold(strings.TrimSpace(e), s.Address) }) {
			continue
		}
		address, name := strings.ToLower(s.Address), strings.ToLower(s.DisplayName)
		switch {
		case strings.HasPrefix(address, query), strings.HasPrefix(name, query):
			prefixed = append(prefixed, s)
		case strings.Contains(address, query), strings.Contains(name, query):
			contained = append(contained, s)
		}
	}
	matches := append(prefixed, contained...)
	if len(matches) == 1 && strings.EqualFold(matches[0].Address, token) {
		return nil
	}
	if len(matches) > limit {
		matches = matches[:limit]
	}
	return matches
}

// ApplyRecipientSuggestion returns the field text after the user chooses
// address: the address alone, or with multi set, the recipients already
// entered followed by the address in place of the part being typed.
func ApplyRecipientSuggestion(value, address string, multi bool) string {
	head, _ := splitRecipientToken(value, multi)
	if head == "" {
		return address
	}
	return head + " " + address
}

// splitRecipientToken splits value into the recipients entered so far, up to
// and including the last delimiter, and the trimmed text being typed. Without
// multi the whole value is being typed.
func splitRecipientToken(value string, multi bool) (head, token string) {
	if multi {
		if i := strings.LastIndexAny(value, recipientDelimiters); i >= 0 {
			return value[:i+1], strings.TrimSpace(value[i+1:])
		}
	}
	return "", strings.TrimSpace(value)
}

func isRecipientDelimiter(r rune) bool { return strings.ContainsRune(recipientDelimiters, r) }

const (
	recipientPaddingX float32 = 10
	recipientPaddingY float32 = 6
)

// recipientChoice is a listed suggestion and the whole text of the field after
// choosing it, which carries the recipients entered before it.
type recipientChoice struct {
	suggestion RecipientSuggestion
	text       string
}

func (r recipientChoice) key() RecipientSuggestion { return r.suggestion }

// choices returns the suggestions to list for the text of the field.
func (r RecipientInputSpec) choices() []recipientChoice {
	if get(r.Disabled) {
		return nil
	}
	value := r.Value.Get()
	matches := MatchRecipientSuggestions(value, get(r.Suggestions), r.Multi, MaxRecipientSuggestions)
	choices := make([]recipientChoice, len(matches))
	for i, match := range matches {
		choices[i] = recipientChoice{suggestion: match, text: ApplyRecipientSuggestion(value, match.Address, r.Multi)}
	}
	return choices
}

// RecipientInput builds a recipient field and returns its input. It looks as a
// text input does, lists the suggestions that match what is typed below it,
// and never limits what can be typed: an address that is no suggestion stays
// as typed. The list is hidden while nothing matches.
func RecipientInput(spec RecipientInputSpec) *ui.TextInputElement {
	p := theme.Of()
	box := ui.ComboboxBase(spec.Value)
	box.Input.Placeholder(spec.Placeholder).AutoComplete(ui.AutoCompleteList)
	box.Input.Key(spec.ID).
		Label(spec.Label).
		Disabled(orZero(spec.Disabled)).
		Style(
			s.Padding(recipientPaddingY, recipientPaddingX), s.Radius(theme.RadiusControl),
			s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border),
			s.Focused(s.BorderColor(p.Primary)),
		)
	if spec.AutoFocus {
		box.Input.AutoFocus()
	}
	box.Popup(func(panel ui.Element) {
		panel.Style(
			s.Padding(theme.SpaceXS), s.Background(p.Elevated), s.BorderWidth(1), s.BorderColor(p.Divider),
			s.Radius(theme.RadiusCard),
		)
		ui.For(spec.choices, recipientChoice.key, func(choice recipientChoice) {
			recipientOption(box.Item(choice.text), choice.suggestion)
		})
	})
	return box.Input
}

func recipientOption(item ui.Element, suggestion RecipientSuggestion) {
	p := theme.Of()
	item.
		Style(
			s.Padding(theme.SpaceS, theme.SpaceM), s.Radius(theme.RadiusControl),
			s.Checked(s.Background(p.ListActive)),
		).
		Children(func() {
			ui.Column().Style(s.Gap(theme.SpaceXXS)).Children(func() {
				if suggestion.DisplayName != "" {
					ui.Text(suggestion.DisplayName).Style(s.SingleLine(true), s.TextColor(p.Text))
				}
				ui.Text(suggestion.Address).
					Style(s.SingleLine(true), s.FontSize(theme.Caption), s.TextColor(p.TextMuted))
			})
		})
}
