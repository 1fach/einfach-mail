package components

import (
	"math"
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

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
	Value       *string
	Suggestions []RecipientSuggestion
	// Multi lets the field hold several recipients separated by commas or
	// semicolons: a suggestion then replaces only the one being typed, and an
	// address already entered is not offered again.
	Multi     bool
	Disabled  bool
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

// RecipientInput builds a recipient field and returns its input. It looks as a
// text input does, lists the suggestions that match what is typed below it,
// and never limits what can be typed: an address that is no suggestion stays
// as typed. The list is hidden while nothing matches.
func RecipientInput(spec RecipientInputSpec) ui.Element {
	c := ui.Current()
	cb := ui.ComboboxBase(spec.Value).Key(spec.ID)
	p, t := theme.Of(), c.Theme()
	// TODO(mygo 1.0): .Border is an attribute now: put s.BorderWidth(…), s.BorderColor(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
	cb.Input.Placeholder(spec.Placeholder).Label(spec.Label).Disabled(spec.Disabled).
		AutoComplete(ui.AutoCompleteList).
		Padding(t.Space(1.5), t.Space(2.5)).Radius(t.Radius).Background(style.Palette.Surface).Border(1, style.Palette.Border)
	if spec.AutoFocus {
		cb.Input.AutoFocus()
	}
	if cb.Input.Focused() {
		// TODO(mygo 1.0): .BorderColor is an attribute now: put s.BorderColor(…) in the element's Style, given a signal or a function of the state
		cb.Input.BorderColor(p.Primary)
	}

	var matches []RecipientSuggestion
	if !spec.Disabled {
		matches = MatchRecipientSuggestions(*spec.Value, spec.Suggestions, spec.Multi, MaxRecipientSuggestions)
	}
	cb.Popup(func(panel ui.Element) {
		// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Border is an attribute now: put s.BorderWidth(…), s.BorderColor(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
		panel.Padding(theme.SpaceXS).Background(p.Elevated).Border(1, p.Divider).Radius(theme.RadiusCard)
		for _, s := range matches {
			// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
			item := cb.Item(s.Address).Padding(theme.SpaceS, theme.SpaceM).Radius(theme.RadiusControl)
			if item.Highlighted() {
				item.Background(p.ListActive)
			}
			item.Children(func() {
				ui.Column().Style(style.Gap(theme.SpaceXXS)).Children(func() {
					if s.DisplayName != "" {
						// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(s.DisplayName).Style(style.SingleLine(true), style.TextColor(p.Text))
					}
					// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(s.Address).Style(style.SingleLine(true), style.FontSize(theme.Caption()), style.TextColor(p.TextMuted))
				})
			})
		}
	})
	// TODO(mygo 1.0): Chosen() is gone: run the code in .OnClick(func() { … })
	if address, ok := cb.Chosen(); ok {
		next := ApplyRecipientSuggestion(*spec.Value, address, spec.Multi)
		cb.Input.ReplaceText(0, math.MaxInt, next)
		cb.Input.SetTextSelection(math.MaxInt, math.MaxInt)
	}
	return cb.Input
}
