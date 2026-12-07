package mail

import (
	"fmt"
	"testing"

	domainshared "einfach-mail/internal/domain/shared"
)

func notifiedTestID(t *testing.T, n int) domainshared.MessageID {
	t.Helper()
	id, err := domainshared.NewMessageID(fmt.Sprintf("message-%d", n))
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestNotifiedMessagesClaimsEachIDOnce(t *testing.T) {
	t.Parallel()
	var notified notifiedMessages
	id := notifiedTestID(t, 1)
	if !notified.claim(id) {
		t.Fatal("first claim refused")
	}
	if notified.claim(id) {
		t.Fatal("second claim of the same ID accepted")
	}
}

func TestNotifiedMessagesStaysBounded(t *testing.T) {
	t.Parallel()
	var notified notifiedMessages
	for n := 0; n < 3*maxNotifiedMessages; n++ {
		notified.claim(notifiedTestID(t, n))
		if size := notified.size(); size > maxNotifiedMessages {
			t.Fatalf("ledger holds %d IDs after %d claims, cap %d", size, n+1, maxNotifiedMessages)
		}
	}
}
