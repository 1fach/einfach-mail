package transport_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"einfach-mail/internal/providers/msgraph/transport"
)

func graphError(code string) string {
	return `{"error":{"code":"` + code + `","message":"synthetic","innerError":{"request-id":"synthetic"}}}`
}

func TestClient_SendClassifiesRefusedSenderApart(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		status int
		body   string
		want   error
	}{
		{"403 send as denied", http.StatusForbidden, graphError("ErrorSendAsDenied"), transport.ErrSenderRejected},
		{"403 send as not allowed", http.StatusForbidden, graphError("ErrorSendAsNotAllowed"), transport.ErrSenderRejected},
		{"403 code ignores case", http.StatusForbidden, graphError("errorsendasdenied"), transport.ErrSenderRejected},
		{"400 invalid sender", http.StatusBadRequest, graphError("ErrorInvalidSender"), transport.ErrSenderRejected},
		{"400 cannot use from address", http.StatusBadRequest, graphError("ErrorCannotUseFromAddress"), transport.ErrSenderRejected},
		{"403 without a body is missing permission", http.StatusForbidden, "", transport.ErrAccessDenied},
		{"403 other code is missing permission", http.StatusForbidden, graphError("ErrorAccessDenied"), transport.ErrAccessDenied},
		{"403 malformed envelope is missing permission", http.StatusForbidden, `{"error":{"code":"ErrorSendAsDenied"}}`, transport.ErrAccessDenied},
		{"403 extra envelope member is missing permission", http.StatusForbidden, `{"error":{"code":"ErrorSendAsDenied","message":"x"},"extra":1}`, transport.ErrAccessDenied},
		{"403 not json is missing permission", http.StatusForbidden, "ErrorSendAsDenied", transport.ErrAccessDenied},
		{"403 oversized body is missing permission", http.StatusForbidden,
			`{"error":{"code":"ErrorSendAsDenied","message":"` + strings.Repeat("x", int(transport.MaxErrorBodyBytes)) + `"}}`, transport.ErrAccessDenied},
		{"400 other code stays a rejection", http.StatusBadRequest, graphError("ErrorInvalidRecipients"), transport.ErrSendRejected},
		{"400 without a body stays a rejection", http.StatusBadRequest, "", transport.ErrSendRejected},
		{"404 sender code is a rejection of the sender", http.StatusNotFound, graphError("ErrorInvalidSender"), transport.ErrSenderRejected},
		{"401 is not a sender problem", http.StatusUnauthorized, graphError("ErrorSendAsDenied"), transport.ErrAccessTokenRejected},
		{"408 stays unknown", http.StatusRequestTimeout, graphError("ErrorSendAsDenied"), transport.ErrSendOutcomeUnknown},
		{"500 stays unknown", http.StatusInternalServerError, graphError("ErrorSendAsDenied"), transport.ErrSendOutcomeUnknown},
		{"302 stays unknown", http.StatusFound, graphError("ErrorSendAsDenied"), transport.ErrSendOutcomeUnknown},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, authority, client := newTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			tok := syntheticAccessToken(t)
			sendURL, _ := authority.MailSendURL()
			draftSendURL, _ := authority.MessageSendDraftURL("draft-1")
			replyAllURL, _ := authority.MessageCreateReplyAllURL("msg-1")
			forwardURL, _ := authority.MessageCreateForwardURL("msg-1")
			calls := map[string]func() error{
				"PostMail":  func() error { return client.PostMail(context.Background(), sendURL, tok, []byte(`{}`)) },
				"SendDraft": func() error { return client.SendDraft(context.Background(), draftSendURL, tok) },
				"CreateReplyAllDraft": func() error {
					_, err := client.PostJSON(context.Background(), transport.PostJSONRequest{Operation: transport.PostReplyAllDraftCreate, URL: replyAllURL, Body: []byte(`{}`)}, tok)
					return err
				},
				"CreateForwardDraft": func() error {
					_, err := client.PostJSON(context.Background(), transport.PostJSONRequest{Operation: transport.PostForwardDraftCreate, URL: forwardURL, Body: []byte(`{}`)}, tok)
					return err
				},
			}
			for name, call := range calls {
				if err := call(); !errors.Is(err, tc.want) {
					t.Errorf("%s error = %v, want %v", name, err, tc.want)
				}
			}
		})
	}
}
