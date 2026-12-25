package mail

import (
	"errors"
	"fmt"
	"testing"

	appaccount "einfach-mail/internal/application/account"
	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
)

func TestSendErrorMessageSaysTheOriginalCouldNotBeRead(t *testing.T) {
	t.Parallel()
	const want = "The original could not be read. Nothing was sent."
	// The read failure keeps its cause, which must not change the text.
	for name, cause := range map[string]error{
		"mailbox full":        appmail.ErrMailboxFull,
		"send refused":        appmail.ErrSendRefused,
		"service unavailable": appshared.ErrServiceUnavailable,
		"access denied":       appshared.ErrAccessDenied,
		"rate limited":        appshared.ErrRateLimited,
		"other":               errors.New("synthetic failure"),
	} {
		err := fmt.Errorf("%w: %w", appmail.ErrReplyQuoteUnavailable, cause)
		for _, provider := range []appaccount.ProviderKind{appaccount.ProviderMicrosoftGraph, appaccount.ProviderExchangeEws} {
			if got := sendErrorMessage(provider, err); got != want {
				t.Errorf("%s on %v: sendErrorMessage = %q, want %q", name, provider, got, want)
			}
		}
	}
}
