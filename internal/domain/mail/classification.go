package mail

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"einfach-mail/internal/domain/shared"
)

// ErrInvalidInferenceClassification reports a classification that is neither
// Focused nor Other.
var ErrInvalidInferenceClassification = errors.New("inference classification must be focused or other")

// InferenceClassification is the Focused or Other view of the Inbox a message
// belongs to.
//
// The zero value is neither. A message whose classification is not known has
// no InferenceClassification at all, so absence is never read as Focused.
type InferenceClassification int

const (
	// InferenceClassificationFocused marks a message in the Focused view.
	InferenceClassificationFocused InferenceClassification = iota + 1
	// InferenceClassificationOther marks a message in the Other view.
	InferenceClassificationOther
)

// ParseInferenceClassification reads the names Microsoft Graph sends and
// accepts (focused, other). The match ignores case and does not trim, so
// anything else, including an empty string, reports false.
func ParseInferenceClassification(raw string) (InferenceClassification, bool) {
	switch {
	case strings.EqualFold(raw, "focused"):
		return InferenceClassificationFocused, true
	case strings.EqualFold(raw, "other"):
		return InferenceClassificationOther, true
	default:
		return 0, false
	}
}

// Valid reports whether c is Focused or Other.
func (c InferenceClassification) Valid() bool {
	return c == InferenceClassificationFocused || c == InferenceClassificationOther
}

// Opposite returns the other view, and false when c is not Focused or Other.
func (c InferenceClassification) Opposite() (InferenceClassification, bool) {
	switch c {
	case InferenceClassificationFocused:
		return InferenceClassificationOther, true
	case InferenceClassificationOther:
		return InferenceClassificationFocused, true
	default:
		return 0, false
	}
}

func (c InferenceClassification) String() string {
	switch c {
	case InferenceClassificationFocused:
		return "Focused"
	case InferenceClassificationOther:
		return "Other"
	default:
		return fmt.Sprintf("InferenceClassification(%d)", int(c))
	}
}

// SenderClassificationOverride is a rule that sends every future message from
// one sender to the Focused or Other view.
type SenderClassificationOverride struct {
	sender      Recipient
	displayName shared.Option[string]
	classifyAs  InferenceClassification
}

// NewSenderClassificationOverride creates a rule for sender.
//
// It returns ErrInvalidRecipient when sender is the zero Recipient and
// ErrInvalidInferenceClassification when classifyAs is neither Focused nor
// Other. A display name is trimmed, and dropped when it is empty, is not valid
// UTF-8, or contains a control character, because the server echoes it back.
func NewSenderClassificationOverride(
	sender Recipient,
	displayName shared.Option[string],
	classifyAs InferenceClassification,
) (SenderClassificationOverride, error) {
	if sender.Value() == "" {
		return SenderClassificationOverride{}, ErrInvalidRecipient
	}
	if !classifyAs.Valid() {
		return SenderClassificationOverride{}, ErrInvalidInferenceClassification
	}
	return SenderClassificationOverride{
		sender:      sender,
		displayName: cleanOverrideDisplayName(displayName),
		classifyAs:  classifyAs,
	}, nil
}

func cleanOverrideDisplayName(name shared.Option[string]) shared.Option[string] {
	raw, ok := name.Get()
	if !ok {
		return name
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || !utf8.ValidString(trimmed) {
		return shared.None[string]()
	}
	for _, r := range trimmed {
		if r < 0x20 || r == 0x7f {
			return shared.None[string]()
		}
	}
	return shared.Some(trimmed)
}

// Sender returns the sender the rule applies to.
func (o SenderClassificationOverride) Sender() Recipient { return o.sender }

// DisplayName returns the sender's cleaned display name, when there is one.
func (o SenderClassificationOverride) DisplayName() shared.Option[string] { return o.displayName }

// ClassifyAs returns the view the sender's future messages go to.
func (o SenderClassificationOverride) ClassifyAs() InferenceClassification { return o.classifyAs }

func (o SenderClassificationOverride) String() string {
	return fmt.Sprintf(
		"SenderClassificationOverride{sender: %s, display_name: %s, classify_as: %v}",
		shared.Redacted, shared.Redacted, o.classifyAs,
	)
}

// Format prints the redacted form for every verb.
func (o SenderClassificationOverride) Format(state fmt.State, _ rune) {
	shared.WriteFormatted(state, o.String())
}
