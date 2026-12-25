package mail

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
)

// A forward that could not be prepared says "Nothing was sent." once, whether
// the reason brings the sentence or not.
func TestForwardThatCouldNotBePreparedSaysNothingWasSentOnce(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		err  error
		want string
	}{
		"busy folder": {
			appshared.ErrOperationInProgress,
			"Forward could not be prepared. Another mail operation is active. Nothing was sent. Try again shortly.",
		},
		"original could not be read": {
			fmt.Errorf("%w: %w", appmail.ErrReplyQuoteUnavailable, errors.New("offline")),
			"Forward could not be prepared. The original could not be read. Nothing was sent.",
		},
		"too long": {
			domainmail.ErrOutgoingBodyTooLarge,
			"Forward could not be prepared. The message is too long. Nothing was sent.",
		},
		"attachment too large": {
			appmail.ErrAttachmentTooLarge,
			"Forward could not be prepared. One or more attachments exceed the mail service size limit. Nothing was sent.",
		},
		"reason without the sentence": {
			appshared.ErrServiceUnavailable,
			"Forward could not be prepared. Nothing was sent. The mail service is unavailable. Your message remains in this composer.",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			v := &View{}
			cs := &composerState{mode: composerForward, status: composerProviderFailed, statusErr: tc.err}

			got, _, _, _ := v.composerStatusDetails(cs)

			if got != tc.want {
				t.Errorf("text = %q\nwant   %q", got, tc.want)
			}
			if n := strings.Count(got, nothingSentSentence); n != 1 {
				t.Errorf("%q says %q %d times", got, nothingSentSentence, n)
			}
		})
	}
}
