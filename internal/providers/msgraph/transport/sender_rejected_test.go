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

func TestClient_SendClassifiesRefusalByErrorCode(t *testing.T) {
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
		{"403 access denied is missing permission", http.StatusForbidden, graphError("ErrorAccessDenied"), transport.ErrAccessDenied},
		{"403 graph access denied is missing permission", http.StatusForbidden, graphError("accessDenied"), transport.ErrAccessDenied},
		{"403 permission code ignores case", http.StatusForbidden, graphError("erroraccessdenied"), transport.ErrAccessDenied},
		{"403 account suspended is a block", http.StatusForbidden, graphError("ErrorAccountSuspend"), transport.ErrSendBlocked},
		{"403 account disabled is a block", http.StatusForbidden, graphError("ErrorAccountDisabled"), transport.ErrSendBlocked},
		{"403 quota exceeded is a full mailbox", http.StatusForbidden, graphError("ErrorQuotaExceeded"), transport.ErrMailboxFull},
		{"400 quota exceeded is a full mailbox", http.StatusBadRequest, graphError("ErrorQuotaExceeded"), transport.ErrMailboxFull},
		{"403 full mailbox code ignores case", http.StatusForbidden, graphError("errorquotaexceeded"), transport.ErrMailboxFull},
		{"400 access denied stays a rejection", http.StatusBadRequest, graphError("ErrorAccessDenied"), transport.ErrSendRejected},
		{"400 graph access denied stays a rejection", http.StatusBadRequest, graphError("accessDenied"), transport.ErrSendRejected},
		{"403 submission quota exceeded is a block", http.StatusForbidden, graphError("ErrorSubmissionQuotaExceeded"), transport.ErrSendBlocked},
		{"403 block code ignores case", http.StatusForbidden, graphError("erroraccountsuspend"), transport.ErrSendBlocked},
		{"400 block code is a block", http.StatusBadRequest, graphError("ErrorSubmissionQuotaExceeded"), transport.ErrSendBlocked},
		{"403 unknown code is refused", http.StatusForbidden, graphError("ErrorSomethingNew"), transport.ErrSendRefused},
		{"403 claims challenge is refused", http.StatusForbidden, graphError("insufficient_claims"), transport.ErrSendRefused},
		{"403 without a body is refused", http.StatusForbidden, "", transport.ErrSendRefused},
		{"403 malformed envelope is refused", http.StatusForbidden, `{"error":{"code":"ErrorAccessDenied"}}`, transport.ErrSendRefused},
		{"403 extra envelope member is refused", http.StatusForbidden, `{"error":{"code":"ErrorAccessDenied","message":"x"},"extra":1}`, transport.ErrSendRefused},
		{"403 not json is refused", http.StatusForbidden, "ErrorAccessDenied", transport.ErrSendRefused},
		{"403 oversized body is refused", http.StatusForbidden,
			`{"error":{"code":"ErrorAccessDenied","message":"` + strings.Repeat("x", int(transport.MaxErrorBodyBytes)) + `"}}`, transport.ErrSendRefused},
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

// A message with attachments and a saved draft reach Graph through other requests. A 403 on
// each of them is told apart by the same codes as a send.
func TestClient_PrepareRequestsClassifyRefusalByErrorCode(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		body string
		want error
	}{
		{"missing permission", graphError("ErrorAccessDenied"), transport.ErrAccessDenied},
		{"blocked account", graphError("ErrorAccountSuspend"), transport.ErrSendBlocked},
		{"full mailbox", graphError("ErrorQuotaExceeded"), transport.ErrMailboxFull},
		{"refused sender", graphError("ErrorSendAsDenied"), transport.ErrSenderRejected},
		{"unknown code", graphError("ErrorSomethingNew"), transport.ErrSendRefused},
		{"no body", "", transport.ErrSendRefused},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, authority, client := newTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(tc.body))
			}))
			tok := syntheticAccessToken(t)
			createURL, _ := authority.MessagesCreateURL()
			attachURL, _ := authority.MessageAttachmentsCreateURL("draft-1")
			sessionURL, _ := authority.MessageAttachmentCreateUploadSessionURL("draft-1")
			updateURL, _ := authority.MessageUpdateURL("draft-1")
			post := func(op transport.PostJSONOperation, target transport.URL) func() error {
				return func() error {
					_, err := client.PostJSON(context.Background(), transport.PostJSONRequest{Operation: op, URL: target, Body: []byte(`{}`)}, tok)
					return err
				}
			}
			calls := map[string]func() error{
				"temporary draft":    post(transport.PostAttachmentDraftCreate, createURL),
				"small attachment":   post(transport.PostAttachmentCreate, attachURL),
				"upload session":     post(transport.PostAttachmentUploadSession, sessionURL),
				"saved draft create": post(transport.PostServerDraftCreate, createURL),
				"saved draft update": func() error {
					_, err := client.PatchJSON(context.Background(), transport.PatchJSONRequest{
						Operation: transport.PatchServerDraftUpdate, URL: updateURL, Body: []byte(`{}`), IfMatch: `W/"synthetic"`,
					}, tok)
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
