package mail

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	appaccount "einfach-mail/internal/application/account"
	appmail "einfach-mail/internal/application/mail"
)

func TestSendErrorMessageNamesTheSizeLimitWhenTheServerRejectsTheSize(t *testing.T) {
	t.Parallel()
	const tooLarge = "One or more attachments exceed the mail service size limit. Nothing was sent."
	const rejected = "The mail service explicitly rejected this message. Check the recipient and subject before trying again."
	// The EWS provider answers ErrorMessageSizeExceeded with an error that is both.
	both := fmt.Errorf("%w: %w", appmail.ErrAttachmentTooLarge, fmt.Errorf("%w: %w", appmail.ErrSendRejected, errors.New("size exceeded")))
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"size and rejection together", both, tooLarge},
		{"size alone", appmail.ErrAttachmentTooLarge, tooLarge},
		{"plain rejection", appmail.ErrSendRejected, rejected},
	} {
		if got := sendErrorMessage(appaccount.ProviderMicrosoftGraph, tc.err); got != tc.want {
			t.Errorf("%s: sendErrorMessage = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestSendErrorMessageTellsAPermissionFromABlockFromAnUnknownRefusal(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		provider appaccount.ProviderKind
		err      error
		want     string
	}{
		{"graph permission", appaccount.ProviderMicrosoftGraph, appmail.ErrSendPermissionRequired,
			"The mail service denied send permission."},
		{"graph block", appaccount.ProviderMicrosoftGraph, appmail.ErrSendBlocked,
			"Microsoft is not letting this account send right now. Nothing was sent. Sign in to Outlook on the web to check."},
		{"graph unknown refusal", appaccount.ProviderMicrosoftGraph, appmail.ErrSendRefused,
			"Microsoft refused to send this message for a reason Einfach Mail does not know. Nothing was sent."},
		{"graph full mailbox", appaccount.ProviderMicrosoftGraph, appmail.ErrMailboxFull,
			"The mailbox is full. Nothing was sent. Make room, then send again."},
		{"exchange full mailbox", appaccount.ProviderExchangeEws, appmail.ErrMailboxFull,
			"The mailbox is full. Nothing was sent. Make room, then send again."},
		{"exchange block", appaccount.ProviderExchangeEws, appmail.ErrSendBlocked,
			"The mail server is not letting this account send right now. Nothing was sent. Ask whoever runs your mail."},
		{"exchange unknown refusal", appaccount.ProviderExchangeEws, appmail.ErrSendRefused,
			"The mail server refused to send this message for a reason Einfach Mail does not know. Nothing was sent."},
		{"block wrapped by the workflow", appaccount.ProviderMicrosoftGraph, fmt.Errorf("send message: %w", appmail.ErrSendBlocked),
			"Microsoft is not letting this account send right now. Nothing was sent. Sign in to Outlook on the web to check."},
	} {
		got := sendErrorMessage(tc.provider, tc.err)
		if got != tc.want {
			t.Errorf("%s: sendErrorMessage = %q, want %q", tc.name, got, tc.want)
		}
		if strings.Contains(got, ";") {
			t.Errorf("%s: %q holds a semicolon", tc.name, got)
		}
		if tc.provider == appaccount.ProviderExchangeEws && (strings.Contains(got, "Microsoft") || strings.Contains(got, "outlook") || strings.Contains(got, "Outlook")) {
			t.Errorf("%s: %q names a service an Exchange account does not have", tc.name, got)
		}
	}
	for _, err := range []error{appmail.ErrSendBlocked, appmail.ErrSendRefused, appmail.ErrMailboxFull} {
		for _, provider := range []appaccount.ProviderKind{appaccount.ProviderMicrosoftGraph, appaccount.ProviderExchangeEws} {
			if got := sendErrorMessage(provider, err); strings.Contains(got, "permission") {
				t.Errorf("%v on %v: %q claims a permission problem", err, provider, got)
			}
		}
	}
}
