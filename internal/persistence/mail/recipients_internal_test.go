package mail

import (
	"database/sql"
	"errors"
	"testing"

	appshared "einfach-mail/internal/application/shared"
)

func TestDecodeMessageContentKeepsBodyAndRecipientsTogether(t *testing.T) {
	t.Parallel()
	none := sql.NullString{}
	text := sql.NullString{String: "text", Valid: true}
	body := sql.NullString{String: "synthetic body", Valid: true}
	recipients := sql.NullString{String: `{"to":[],"cc":[],"bcc":[],"unlisted":0}`, Valid: true}

	if content, err := decodeMessageContent(storedContent{}); err != nil || content.IsSome() {
		t.Fatalf("no body and no recipients = (%v, %v), want no content", content.IsSome(), err)
	}
	if content, err := decodeMessageContent(storedContent{text, body, recipients}); err != nil || !content.IsSome() {
		t.Fatalf("body with recipients = (%v, %v), want content", content.IsSome(), err)
	}
	// The CHECK constraint refuses both of these rows, so only a decoder that
	// ignores the rule would let one through.
	for name, stored := range map[string]storedContent{
		"body without recipients": {text, body, none},
		"recipients without body": {none, none, recipients},
	} {
		if _, err := decodeMessageContent(stored); !errors.Is(err, appshared.ErrCacheInvalidData) {
			t.Errorf("%s: error = %v, want ErrCacheInvalidData", name, err)
		}
	}
}
