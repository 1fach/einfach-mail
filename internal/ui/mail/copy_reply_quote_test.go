package mail

import (
	"errors"
	"fmt"
	"testing"

	appaccount "einfach-mail/internal/application/account"
	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
)

func TestSendErrorMessageSaysTheOriginalCouldNotBeRead(t *testing.T) {
	t.Parallel()
	const want = "The original could not be read. Nothing was sent."
	// The read failure keeps its cause, which must not change the text.
	for name, cause := range map[string]error{
		"mailbox full":        appmail.ErrMailboxFull,
		"send refused":        appmail.ErrSendRefused,
		"service unavailable": appshared.ErrServiceUnavailable,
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

func TestSendErrorMessageForABusyFolderAndATooLongMessage(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		err  error
		want string
	}{
		"busy": {appshared.ErrOperationInProgress, "Another mail operation is active. Nothing was sent. Try again shortly."},
		"busy while reading the original": {
			fmt.Errorf("%w: %w", appmail.ErrReplyQuoteUnavailable, appshared.ErrOperationInProgress),
			"Another mail operation is active. Nothing was sent. Try again shortly.",
		},
		"too long":                     {domainmail.ErrOutgoingBodyTooLarge, "The message is too long. Nothing was sent."},
		"refused read of the original": {appmail.ErrReplyQuoteUnavailable, "The original could not be read. Nothing was sent."},
	} {
		for _, provider := range []appaccount.ProviderKind{appaccount.ProviderMicrosoftGraph, appaccount.ProviderExchangeEws} {
			if got := sendErrorMessage(provider, tt.err); got != tt.want {
				t.Errorf("%s on %v: sendErrorMessage = %q, want %q", name, provider, got, tt.want)
			}
		}
	}
}
