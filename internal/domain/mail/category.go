package mail

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"einfach-mail/internal/domain/shared"
)

const (
	// MaxCategoryNameRunes is the longest category name, in runes.
	MaxCategoryNameRunes = 255
	// MaxMessageCategories is the most categories one message carries.
	MaxMessageCategories = 64
	// MaxMasterCategories is the most catalog entries a mailbox keeps or a
	// provider reads.
	MaxMasterCategories = 500

	redactedCategoryName = "CategoryName(" + shared.Redacted + ")"
)

var (
	// ErrInvalidCategoryName reports a category name that is empty, too long,
	// not valid UTF-8, or that holds a control or bidirectional formatting character.
	ErrInvalidCategoryName = errors.New("category name is invalid")
	// ErrInvalidMasterCategory reports a catalog entry with a bad identifier,
	// name, or color.
	ErrInvalidMasterCategory = errors.New("master category is invalid")
	// ErrTooManyCategories reports more than MaxMessageCategories distinct categories.
	ErrTooManyCategories = errors.New("too many categories")
)

// CategoryColor is the color a category has in the catalog: none, or one of
// the 25 presets Microsoft Graph names preset0 through preset24.
//
// The zero value is None, which is a valid color.
type CategoryColor int

const (
	// CategoryColorNone is a category with no color.
	CategoryColorNone CategoryColor = iota
	// CategoryColorPreset0 is the first of 25 preset colors. The presets run in
	// order up to CategoryColorPreset24.
	CategoryColorPreset0
	CategoryColorPreset1
	CategoryColorPreset2
	CategoryColorPreset3
	CategoryColorPreset4
	CategoryColorPreset5
	CategoryColorPreset6
	CategoryColorPreset7
	CategoryColorPreset8
	CategoryColorPreset9
	CategoryColorPreset10
	CategoryColorPreset11
	CategoryColorPreset12
	CategoryColorPreset13
	CategoryColorPreset14
	CategoryColorPreset15
	CategoryColorPreset16
	CategoryColorPreset17
	CategoryColorPreset18
	CategoryColorPreset19
	CategoryColorPreset20
	CategoryColorPreset21
	CategoryColorPreset22
	CategoryColorPreset23
	CategoryColorPreset24
)

const presetColorCount = int(CategoryColorPreset24)

// ParseCategoryColor reads the color names Microsoft Graph sends (none,
// preset0 through preset24). The match ignores case and does not trim, so
// anything else reports (CategoryColorNone, false).
func ParseCategoryColor(raw string) (CategoryColor, bool) {
	if strings.EqualFold(raw, "none") {
		return CategoryColorNone, true
	}
	const prefix = "preset"
	if len(raw) <= len(prefix) || !strings.EqualFold(raw[:len(prefix)], prefix) {
		return CategoryColorNone, false
	}
	digits := raw[len(prefix):]
	if len(digits) > 2 || (len(digits) == 2 && digits[0] == '0') {
		return CategoryColorNone, false
	}
	for i := 0; i < len(digits); i++ {
		if digits[i] < '0' || digits[i] > '9' {
			return CategoryColorNone, false
		}
	}
	index, err := strconv.Atoi(digits)
	if err != nil || index >= presetColorCount {
		return CategoryColorNone, false
	}
	return CategoryColorPreset0 + CategoryColor(index), true
}

// Valid reports whether c is None or one of the 25 presets.
func (c CategoryColor) Valid() bool { return c >= CategoryColorNone && c <= CategoryColorPreset24 }

// WireName returns the name Microsoft Graph uses, or "" for an invalid color.
func (c CategoryColor) WireName() string {
	if !c.Valid() {
		return ""
	}
	if c == CategoryColorNone {
		return "none"
	}
	return "preset" + strconv.Itoa(int(c-CategoryColorPreset0))
}

// PresetIndex returns 0 through 24 and true for a preset, and -1 and false for
// None or an invalid color.
func (c CategoryColor) PresetIndex() (int, bool) {
	if c < CategoryColorPreset0 || c > CategoryColorPreset24 {
		return -1, false
	}
	return int(c - CategoryColorPreset0), true
}

func (c CategoryColor) String() string {
	if name := c.WireName(); name != "" {
		return name
	}
	return fmt.Sprintf("CategoryColor(%d)", int(c))
}

// CategoryName is a validated category name. Category names are private to the
// mailbox owner, so every fmt verb prints a placeholder.
//
// The zero value is empty and invalid.
type CategoryName struct{ value string }

// ParseCategoryName trims surrounding spaces and validates raw.
//
// It returns ErrInvalidCategoryName for an empty name, a name that is not valid
// UTF-8 or is longer than MaxCategoryNameRunes, and a name that holds a control
// character, a line or paragraph separator, or a Unicode bidirectional
// override, embedding, or isolate, because names are echoed into the interface.
func ParseCategoryName(raw string) (CategoryName, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || !utf8.ValidString(trimmed) || utf8.RuneCountInString(trimmed) > MaxCategoryNameRunes {
		return CategoryName{}, ErrInvalidCategoryName
	}
	for _, r := range trimmed {
		if isForbiddenTextRune(r) {
			return CategoryName{}, ErrInvalidCategoryName
		}
	}
	return CategoryName{value: trimmed}, nil
}

func isForbiddenTextRune(r rune) bool {
	switch {
	case r < 0x20, r == 0x7f, r >= 0x80 && r <= 0x9f:
		return true
	case r == 0x2028, r == 0x2029, r == 0x061c:
		return true
	case r >= 0x200e && r <= 0x200f, r >= 0x202a && r <= 0x202e, r >= 0x2066 && r <= 0x2069:
		return true
	default:
		return false
	}
}

// Value returns the name. It is empty for the zero CategoryName.
func (n CategoryName) Value() string { return n.value }

// EqualFold reports whether n and other are the same name ignoring case.
func (n CategoryName) EqualFold(other CategoryName) bool {
	return strings.EqualFold(n.value, other.value)
}

func (n CategoryName) String() string { return redactedCategoryName }

// GoString prints the placeholder for %#v.
func (n CategoryName) GoString() string { return redactedCategoryName }

// Format prints the redacted form for every verb.
func (n CategoryName) Format(state fmt.State, _ rune) {
	shared.WriteFormatted(state, redactedCategoryName)
}

// MasterCategory is one entry of the mailbox category catalog.
type MasterCategory struct {
	id          string
	displayName CategoryName
	color       CategoryColor
}

// NewMasterCategory creates a catalog entry.
//
// It returns ErrInvalidMasterCategory when id is blank, longer than 512 bytes,
// not valid UTF-8, or holds a control character, when displayName is the zero
// CategoryName, or when color is not None or a preset.
func NewMasterCategory(id string, displayName CategoryName, color CategoryColor) (MasterCategory, error) {
	if !validServerID(id) || displayName.value == "" || !color.Valid() {
		return MasterCategory{}, ErrInvalidMasterCategory
	}
	return MasterCategory{id: id, displayName: displayName, color: color}, nil
}

// maxServerIDBytes is the longest server identifier a catalog entry or a
// contact keeps.
const maxServerIDBytes = 512

// validServerID reports whether id is a usable provider identifier: not blank,
// at most maxServerIDBytes, valid UTF-8, and free of control characters.
func validServerID(id string) bool {
	return strings.TrimSpace(id) != "" && len(id) <= maxServerIDBytes && utf8.ValidString(id) &&
		strings.IndexFunc(id, unicode.IsControl) < 0
}

// ID returns the server identifier of the category.
func (c MasterCategory) ID() string { return c.id }

// DisplayName returns the category name.
func (c MasterCategory) DisplayName() CategoryName { return c.displayName }

// Color returns the category color.
func (c MasterCategory) Color() CategoryColor { return c.color }

func (c MasterCategory) String() string {
	return fmt.Sprintf("MasterCategory{id: %s, display_name: %s, color: %v}", shared.Redacted, shared.Redacted, c.color)
}

// GoString prints the redacted form for %#v.
func (c MasterCategory) GoString() string { return c.String() }

// Format prints the redacted form for every verb.
func (c MasterCategory) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, c.String()) }

// NormalizeCategories removes duplicates that differ only in case, keeping the
// first casing and the order of first appearance. It returns a new, non-nil
// slice and leaves categories alone.
//
// It returns ErrInvalidCategoryName for a zero name, and ErrTooManyCategories
// when more than MaxMessageCategories distinct names remain.
func NormalizeCategories(categories []CategoryName) ([]CategoryName, error) {
	normalized := make([]CategoryName, 0, len(categories))
	for _, category := range categories {
		if category.value == "" {
			return nil, ErrInvalidCategoryName
		}
		if containsCategory(normalized, category) {
			continue
		}
		if len(normalized) == MaxMessageCategories {
			return nil, ErrTooManyCategories
		}
		normalized = append(normalized, category)
	}
	return normalized, nil
}

func containsCategory(categories []CategoryName, name CategoryName) bool {
	for _, existing := range categories {
		if existing.EqualFold(name) {
			return true
		}
	}
	return false
}

// EqualCategorySetsCaseInsensitive reports whether a and b hold the same names
// ignoring case, order, and duplicates.
func EqualCategorySetsCaseInsensitive(a, b []CategoryName) bool {
	for _, name := range a {
		if !containsCategory(b, name) {
			return false
		}
	}
	for _, name := range b {
		if !containsCategory(a, name) {
			return false
		}
	}
	return true
}
