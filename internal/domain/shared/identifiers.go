package shared

import (
	"errors"
	"fmt"
)

var ErrEmptyIdentifier = errors.New("identifier must not be empty")

// AccountID, like the other provider identifiers here, is opaque. It is kept
// exactly as the provider issued it.
type AccountID struct{ value string }

type FolderID struct{ value string }

type MessageID struct{ value string }

type EventID struct{ value string }

func NewAccountID(value string) (AccountID, error) {
	if value == "" {
		return AccountID{}, ErrEmptyIdentifier
	}
	return AccountID{value: value}, nil
}

func NewFolderID(value string) (FolderID, error) {
	if value == "" {
		return FolderID{}, ErrEmptyIdentifier
	}
	return FolderID{value: value}, nil
}

func NewMessageID(value string) (MessageID, error) {
	if value == "" {
		return MessageID{}, ErrEmptyIdentifier
	}
	return MessageID{value: value}, nil
}

func NewEventID(value string) (EventID, error) {
	if value == "" {
		return EventID{}, ErrEmptyIdentifier
	}
	return EventID{value: value}, nil
}

func (id AccountID) Value() string { return id.value }

func (id FolderID) Value() string { return id.value }

func (id MessageID) Value() string { return id.value }

func (id EventID) Value() string { return id.value }

func (AccountID) String() string { return "AccountID(" + Redacted + ")" }
func (FolderID) String() string  { return "FolderID(" + Redacted + ")" }
func (MessageID) String() string { return "MessageID(" + Redacted + ")" }
func (EventID) String() string   { return "EventID(" + Redacted + ")" }

func (id AccountID) Format(state fmt.State, _ rune) { WriteFormatted(state, id.String()) }

func (id FolderID) Format(state fmt.State, _ rune) { WriteFormatted(state, id.String()) }

func (id MessageID) Format(state fmt.State, _ rune) { WriteFormatted(state, id.String()) }

func (id EventID) Format(state fmt.State, _ rune) { WriteFormatted(state, id.String()) }
