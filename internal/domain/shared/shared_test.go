package shared_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/domain/shared/redacttest"
)

func TestIdentifiersRejectEmptyProviderValues(t *testing.T) {
	t.Parallel()
	constructors := map[string]func(string) error{
		"account": func(v string) error { _, err := shared.NewAccountID(v); return err },
		"folder":  func(v string) error { _, err := shared.NewFolderID(v); return err },
		"message": func(v string) error { _, err := shared.NewMessageID(v); return err },
		"event":   func(v string) error { _, err := shared.NewEventID(v); return err },
	}
	for name, construct := range constructors {
		if err := construct(""); !errors.Is(err, shared.ErrEmptyIdentifier) {
			t.Errorf("%s: got %v, want ErrEmptyIdentifier", name, err)
		}
	}
}

func TestIdentifiersPreserveProviderValuesExactly(t *testing.T) {
	t.Parallel()
	for _, value := range []string{"AbC/9-Q", " ", "  padded  "} {
		id, err := shared.NewMessageID(value)
		if err != nil {
			t.Fatalf("NewMessageID(%q): %v", value, err)
		}
		if id.Value() != value {
			t.Errorf("Value() = %q, want %q", id.Value(), value)
		}
	}
}

func TestIdentifierFormattingRedactsEveryKind(t *testing.T) {
	t.Parallel()
	account, _ := shared.NewAccountID("account-id-marker")
	folder, _ := shared.NewFolderID("folder-id-marker")
	message, _ := shared.NewMessageID("message-id-marker")
	event, _ := shared.NewEventID("event-id-marker")
	values := []struct {
		value  any
		marker string
	}{
		{account, "account-id-marker"},
		{folder, "folder-id-marker"},
		{message, "message-id-marker"},
		{event, "event-id-marker"},
		{&account, "account-id-marker"},
		{[]shared.EventID{event}, "event-id-marker"},
		{struct{ Visible shared.FolderID }{folder}, "folder-id-marker"},
	}
	for _, tc := range values {
		redacttest.AssertHides(t, tc.value, tc.marker)
		if !strings.Contains(redacttest.Format(tc.value), shared.Redacted) {
			t.Errorf("%T output omitted the redaction marker", tc.value)
		}
	}
}

func TestIdentifierErrorMessage(t *testing.T) {
	t.Parallel()
	if got := shared.ErrEmptyIdentifier.Error(); got != "identifier must not be empty" {
		t.Errorf("message = %q", got)
	}
}

func TestOptionDistinguishesAbsentFromZero(t *testing.T) {
	t.Parallel()
	if _, ok := shared.None[string]().Get(); ok {
		t.Error("None reported a value")
	}
	var zero shared.Option[string]
	if zero.IsSome() {
		t.Error("zero Option reported a value")
	}
	value, ok := shared.Some("").Get()
	if !ok || value != "" {
		t.Errorf("Some(\"\") = %q, %v", value, ok)
	}
	if shared.Some("a") != shared.Some("a") || shared.Some("a") == shared.None[string]() {
		t.Error("Option equality does not follow presence and value")
	}
}

func TestOptionFormatsItsValueWithTheSameVerb(t *testing.T) {
	t.Parallel()
	id, _ := shared.NewFolderID("folder-id-marker")
	redacttest.AssertHides(t, shared.Some(id), "folder-id-marker")
	if got := fmt.Sprintf("%v", shared.Some(3)); got != "Some(3)" {
		t.Errorf("Some(3) = %q", got)
	}
	if got := fmt.Sprintf("%v", shared.None[int]()); got != "None" {
		t.Errorf("None = %q", got)
	}
}

func TestParseUUIDAcceptsEveryTextForm(t *testing.T) {
	t.Parallel()
	const want = "67e55044-10b1-426f-9247-bb680e5fe0c8"
	inputs := []string{
		want,
		"67E55044-10B1-426F-9247-BB680E5FE0C8",
		"67e5504410b1426f9247bb680e5fe0c8",
		"{67e55044-10b1-426f-9247-bb680e5fe0c8}",
		"urn:uuid:67e55044-10b1-426f-9247-bb680e5fe0c8",
		"URN:UUID:67e55044-10b1-426f-9247-bb680e5fe0c8",
	}
	for _, input := range inputs {
		id, err := shared.ParseUUID(input)
		if err != nil {
			t.Errorf("ParseUUID(%q): %v", input, err)
			continue
		}
		if id.String() != want {
			t.Errorf("ParseUUID(%q) = %s, want %s", input, id, want)
		}
	}
}

func TestParseUUIDRejectsOtherShapes(t *testing.T) {
	t.Parallel()
	inputs := []string{
		"",
		"not-a-uuid",
		"67e55044-10b1-426f-9247-bb680e5fe0c",
		"67e55044x10b1-426f-9247-bb680e5fe0c8",
		"67e55044-10b1-426f-9247-bb680e5fe0cg",
		"(67e55044-10b1-426f-9247-bb680e5fe0c8)",
		"urn:uuie:67e55044-10b1-426f-9247-bb680e5fe0c8",
		"67e5504410b1426f9247bb680e5fe0c8a",
		" 67e55044-10b1-426f-9247-bb680e5fe0c8",
	}
	for _, input := range inputs {
		if _, err := shared.ParseUUID(input); !errors.Is(err, shared.ErrInvalidUUID) {
			t.Errorf("ParseUUID(%q) error = %v, want ErrInvalidUUID", input, err)
		}
	}
}

func TestNewRandomUUIDIsVersion4AndRoundTrips(t *testing.T) {
	t.Parallel()
	first := shared.NewRandomUUID()
	if first == shared.NewRandomUUID() {
		t.Error("two random UUIDs were equal")
	}
	if first[6]>>4 != 4 || first[8]>>6 != 0b10 {
		t.Errorf("UUID %s is not an RFC 4122 version 4 value", first)
	}
	parsed, err := shared.ParseUUID(first.String())
	if err != nil || parsed != first {
		t.Errorf("round trip = %s, %v; want %s", parsed, err, first)
	}
}
