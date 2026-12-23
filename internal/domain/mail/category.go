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
	MaxCategoryNameRunes = 255
	MaxMessageCategories = 64
	// MaxMasterCategories bounds the catalog a mailbox keeps and a provider reads.
	MaxMasterCategories = 500

	redactedCategoryName = "CategoryName(" + shared.Redacted + ")"
)

var (
	ErrInvalidCategoryName   = errors.New("category name is invalid")
	ErrInvalidMasterCategory = errors.New("master category is invalid")
	ErrTooManyCategories     = errors.New("too many categories")
)

// CategoryColor is none or one of the 25 presets Microsoft Graph names preset0
// through preset24. The zero value is none, which is valid.
type CategoryColor int

const (
	CategoryColorNone CategoryColor = iota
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

// ParseCategoryColor reads Graph's color names. It ignores case and does not
// trim. Anything else reports (CategoryColorNone, false).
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

func (c CategoryColor) Valid() bool { return c >= CategoryColorNone && c <= CategoryColorPreset24 }

// WireName returns Graph's name, or "" for an invalid color.
func (c CategoryColor) WireName() string {
	if !c.Valid() {
		return ""
	}
	if c == CategoryColorNone {
		return "none"
	}
	return "preset" + strconv.Itoa(int(c-CategoryColorPreset0))
}

// PresetIndex returns -1 and false for none or an invalid color.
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

// CategoryName is a validated category name. It is private to the mailbox
// owner, so fmt never prints it. The zero value is invalid.
type CategoryName struct{ value string }

// ParseCategoryName trims raw. It returns ErrInvalidCategoryName if the result
// is empty, not valid UTF-8, or longer than MaxCategoryNameRunes. Names are
// echoed into the interface, so it also rejects control characters, line and
// paragraph separators, and bidirectional controls.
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

func (n CategoryName) Value() string { return n.value }

func (n CategoryName) EqualFold(other CategoryName) bool {
	return strings.EqualFold(n.value, other.value)
}

func (n CategoryName) String() string { return redactedCategoryName }

func (n CategoryName) GoString() string { return redactedCategoryName }

func (n CategoryName) Format(state fmt.State, _ rune) {
	shared.WriteFormatted(state, redactedCategoryName)
}

type MasterCategory struct {
	id          string
	displayName CategoryName
	color       CategoryColor
}

// NewMasterCategory returns ErrInvalidMasterCategory for an unusable id, a zero
// displayName, or an invalid color.
func NewMasterCategory(id string, displayName CategoryName, color CategoryColor) (MasterCategory, error) {
	if !validServerID(id) || displayName.value == "" || !color.Valid() {
		return MasterCategory{}, ErrInvalidMasterCategory
	}
	return MasterCategory{id: id, displayName: displayName, color: color}, nil
}

const maxServerIDBytes = 512

func validServerID(id string) bool {
	return strings.TrimSpace(id) != "" && len(id) <= maxServerIDBytes && utf8.ValidString(id) &&
		strings.IndexFunc(id, unicode.IsControl) < 0
}

func (c MasterCategory) ID() string { return c.id }

func (c MasterCategory) DisplayName() CategoryName { return c.displayName }

func (c MasterCategory) Color() CategoryColor { return c.color }

func (c MasterCategory) String() string {
	return fmt.Sprintf("MasterCategory{id: %s, display_name: %s, color: %v}", shared.Redacted, shared.Redacted, c.color)
}

func (c MasterCategory) GoString() string { return c.String() }

func (c MasterCategory) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, c.String()) }

// NormalizeCategories returns a new, non-nil slice without case-only
// duplicates, keeping the first casing and order. It returns
// ErrInvalidCategoryName for a zero name and ErrTooManyCategories for more than
// MaxMessageCategories distinct names.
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
