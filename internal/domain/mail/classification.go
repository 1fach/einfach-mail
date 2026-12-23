package mail

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"einfach-mail/internal/domain/shared"
)

var ErrInvalidInferenceClassification = errors.New("inference classification must be focused or other")

// InferenceClassification is the Focused or Other view of the Inbox. The zero
// value is neither. A message whose classification is unknown has none at all,
// so absence is never read as Focused.
type InferenceClassification int

const (
	InferenceClassificationFocused InferenceClassification = iota + 1
	InferenceClassificationOther
)

// ParseInferenceClassification reads Microsoft Graph's names. It ignores case
// and does not trim. Anything else, including "", reports false.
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

func (c InferenceClassification) Valid() bool {
	return c == InferenceClassificationFocused || c == InferenceClassificationOther
}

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

// NewSenderClassificationOverride returns ErrInvalidRecipient for a zero sender
// and ErrInvalidInferenceClassification for an invalid classifyAs. The server
// echoes the display name back, so it is trimmed, and dropped if it is empty,
// not valid UTF-8, or holds a control character.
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

func (o SenderClassificationOverride) Sender() Recipient { return o.sender }

func (o SenderClassificationOverride) DisplayName() shared.Option[string] { return o.displayName }

func (o SenderClassificationOverride) ClassifyAs() InferenceClassification { return o.classifyAs }

func (o SenderClassificationOverride) String() string {
	return fmt.Sprintf(
		"SenderClassificationOverride{sender: %s, display_name: %s, classify_as: %v}",
		shared.Redacted, shared.Redacted, o.classifyAs,
	)
}

func (o SenderClassificationOverride) Format(state fmt.State, _ rune) {
	shared.WriteFormatted(state, o.String())
}
