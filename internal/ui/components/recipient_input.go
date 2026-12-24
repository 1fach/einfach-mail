package components

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	s "github.com/egoist/mygo/style"

	"einfach-mail/internal/ui/theme"
)

const MaxRecipientSuggestions = 6

const recipientDelimiters = ",;"

// RecipientSuggestion's DisplayName may be empty.
type RecipientSuggestion struct {
	DisplayName string
	Address     string
}

type RecipientInputSpec struct {
	ID          string
	Label       string
	Placeholder string
	Value       *ui.Signal[string]
	Suggestions func() []RecipientSuggestion
	// Multi takes several recipients: a suggestion replaces only the one being
	// typed.
	Multi     bool
	Disabled  func() bool
	AutoFocus bool
	// Inline lays the input out in a form row that draws its own rule: no
	// border, fill or padding. With Multi it also shows each address entered as
	// a chip before the input, which is then where the next is typed. Value
	// stays the one copy of the text. An address that is not Valid stays in the
	// input as typed.
	Inline bool
	// Valid tells whether a token is an address worth a chip. Without it every
	// token is.
	Valid func(address string) bool
}

// MatchRecipientSuggestions returns up to limit suggestions whose address or
// display name contains the typed text, ignoring case, with prefix matches
// first. The typed text is the trimmed value, or with multi set the part after
// the last delimiter. Empty text and a complete address match nothing, and with
// multi set addresses already entered are left out.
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

func ApplyRecipientSuggestion(value, address string, multi bool) string {
	head, _ := splitRecipientToken(value, multi)
	if head == "" {
		return address
	}
	return head + " " + address
}

// splitRecipientToken's head runs up to and including the last delimiter.
// Without multi the whole value is the token.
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

type recipientChoice struct {
	suggestion RecipientSuggestion
	text       string
}

func (r recipientChoice) key() RecipientSuggestion { return r.suggestion }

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

// RecipientInput never limits what can be typed: an address that is no
// suggestion stays as typed.
func RecipientInput(spec RecipientInputSpec) *ui.TextInputElement {
	if spec.Inline && spec.Multi {
		return chipRecipientInput(spec)
	}
	p := theme.Of()
	look := s.Of(
		s.Padding(recipientPaddingY, recipientPaddingX), s.Radius(theme.RadiusControl),
		s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border),
		s.Focused(s.BorderColor(p.Primary)),
	)
	if spec.Inline {
		look = s.Of(s.Grow(1), s.MinWidth(0), s.Padding(0), s.BorderWidth(0), s.Background(s.Transparent))
	}
	return recipientCombobox(spec, spec.Value, spec.choices, look)
}

// recipientCombobox is the input of both looks: it edits text, and offers
// choices below.
func recipientCombobox(spec RecipientInputSpec, text *ui.Signal[string], choices func() []recipientChoice, look s.Attr) *ui.TextInputElement {
	p := theme.Of()
	box := ui.ComboboxBase(text)
	box.Input.Placeholder(spec.Placeholder).AutoComplete(ui.AutoCompleteList)
	box.Input.Key(spec.ID).
		Label(spec.Label).
		Disabled(orZero(spec.Disabled)).
		Style(look)
	if spec.AutoFocus {
		box.Input.AutoFocus()
	}
	box.Popup(func(panel ui.Element) {
		panel.Style(
			s.Padding(theme.SpaceXS), s.Background(p.Elevated), s.BorderWidth(1), s.BorderColor(p.Divider),
			s.Radius(theme.RadiusCard),
		)
		ui.For(choices, recipientChoice.key, func(choice recipientChoice) {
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
