package mail

import (
	"errors"
	"fmt"
	"testing"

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
		if got := sendErrorMessage(tc.err); got != tc.want {
			t.Errorf("%s: sendErrorMessage = %q, want %q", tc.name, got, tc.want)
		}
	}
}
