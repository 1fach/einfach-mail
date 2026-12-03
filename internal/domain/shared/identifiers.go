package shared

import (
	"errors"
	"fmt"
)

// ErrEmptyIdentifier reports an empty provider identifier.
var ErrEmptyIdentifier = errors.New("identifier must not be empty")

// AccountID is an opaque identifier for a connected provider account.
type AccountID struct{ value string }

// FolderID is an opaque identifier for a mail folder.
type FolderID struct{ value string }

// MessageID is an opaque identifier for a mail message.
type MessageID struct{ value string }

// EventID is an opaque identifier for a calendar event.
type EventID struct{ value string }

// NewAccountID keeps a non-empty provider account identifier exactly as issued.
func NewAccountID(value string) (AccountID, error) {
	if value == "" {
		return AccountID{}, ErrEmptyIdentifier
	}
	return AccountID{value: value}, nil
}

// NewFolderID keeps a non-empty provider folder identifier exactly as issued.
func NewFolderID(value string) (FolderID, error) {
	if value == "" {
		return FolderID{}, ErrEmptyIdentifier
	}
	return FolderID{value: value}, nil
}

// NewMessageID keeps a non-empty provider message identifier exactly as issued.
func NewMessageID(value string) (MessageID, error) {
	if value == "" {
		return MessageID{}, ErrEmptyIdentifier
	}
	return MessageID{value: value}, nil
}

// NewEventID keeps a non-empty provider event identifier exactly as issued.
func NewEventID(value string) (EventID, error) {
	if value == "" {
		return EventID{}, ErrEmptyIdentifier
	}
	return EventID{value: value}, nil
}

// Value returns the exact provider-issued identifier without normalization.
func (id AccountID) Value() string { return id.value }

// Value returns the exact provider-issued identifier without normalization.
func (id FolderID) Value() string { return id.value }

// Value returns the exact provider-issued identifier without normalization.
func (id MessageID) Value() string { return id.value }

// Value returns the exact provider-issued identifier without normalization.
func (id EventID) Value() string { return id.value }

func (AccountID) String() string { return "AccountID(" + Redacted + ")" }
func (FolderID) String() string  { return "FolderID(" + Redacted + ")" }
func (MessageID) String() string { return "MessageID(" + Redacted + ")" }
func (EventID) String() string   { return "EventID(" + Redacted + ")" }

// Format prints the redacted form for every verb.
func (id AccountID) Format(state fmt.State, _ rune) { WriteFormatted(state, id.String()) }

// Format prints the redacted form for every verb.
func (id FolderID) Format(state fmt.State, _ rune) { WriteFormatted(state, id.String()) }

// Format prints the redacted form for every verb.
func (id MessageID) Format(state fmt.State, _ rune) { WriteFormatted(state, id.String()) }

// Format prints the redacted form for every verb.
func (id EventID) Format(state fmt.State, _ rune) { WriteFormatted(state, id.String()) }
