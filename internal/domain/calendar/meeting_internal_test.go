package calendar

import (
	"errors"
	"testing"

	"einfach-mail/internal/domain/mail"
)

// TestNormalizeAttendeesRefusesAnAttendeeOfAnUnknownType guards the list
// against a value the constructors cannot make, which a field written
// directly in this package could.
func TestNormalizeAttendeesRefusesAnAttendeeOfAnUnknownType(t *testing.T) {
	address, err := mail.ParseRecipient("guest@example.test")
	if err != nil {
		t.Fatalf("ParseRecipient() error = %v", err)
	}
	for _, kind := range []AttendeeType{0, AttendeeResource + 1} {
		_, err := NormalizeAttendees([]Attendee{{address: address, kind: kind}})
		if !errors.Is(err, ErrInvalidAttendee) {
			t.Errorf("NormalizeAttendees(kind %d) error = %v, want ErrInvalidAttendee", kind, err)
		}
	}
}
