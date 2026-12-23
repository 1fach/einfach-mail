package account

import (
	"strings"
	"testing"

	appaccount "einfach-mail/internal/application/account"
)

func TestPermissionReviewSaysTheMessageIsNotSentYet(t *testing.T) {
	t.Parallel()
	text := PermissionReviewDisclosure(appaccount.PermissionSendMail)
	if !strings.Contains(text, "not sent until you press Send again") {
		t.Fatalf("disclosure %q does not say that the message is still unsent", text)
	}
}
