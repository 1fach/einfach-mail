package provider_test

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	appaccount "einfach-mail/internal/application/account"
	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

const refusalCanary = "synthetic personal text"

func countActions(srv *syntheticEWS, action string) int {
	n := 0
	for _, request := range srv.recorded() {
		if request.Action == action {
			n++
		}
	}
	return n
}

// TestMailSend_RefusalMeansTheSameInEveryPath checks that a refused send is told apart by the
// response code in each way a message is submitted, that nothing is retried, and that the
// server's text never reaches the error.
func TestMailSend_RefusalMeansTheSameInEveryPath(t *testing.T) {
	t.Parallel()
	type refusal struct {
		name string
		// reply answers the dispatching request, a CreateItem or a SendItem.
		reply func(srv *syntheticEWS, action string) (int, string)
		want  error
		not   []error
	}
	byCode := func(code string) func(*syntheticEWS, string) (int, string) {
		return func(srv *syntheticEWS, action string) (int, string) {
			return http.StatusOK, srv.envelope(`<m:` + action + `Response><m:ResponseMessages><m:` + action + `ResponseMessage ResponseClass="Error">` +
				`<m:MessageText>` + refusalCanary + `</m:MessageText><m:ResponseCode>` + code + `</m:ResponseCode>` +
				`</m:` + action + `ResponseMessage></m:ResponseMessages></m:` + action + `Response>`)
		}
	}
	notPermission := []error{appmail.ErrSendPermissionRequired}
	cases := []refusal{
		{"access denied", byCode("ErrorAccessDenied"), appmail.ErrSendPermissionRequired, []error{appmail.ErrSendBlocked, appmail.ErrSendRefused}},
		{"send as denied", byCode("ErrorSendAsDenied"), appmail.ErrSendPermissionRequired, []error{appmail.ErrSendBlocked, appmail.ErrSendRefused}},
		{"insufficient privilege", byCode("ErrorInsufficientPrivilege"), appmail.ErrSendPermissionRequired, []error{appmail.ErrSendBlocked, appmail.ErrSendRefused}},
		{"account disabled", byCode("ErrorAccountDisabled"), appmail.ErrSendBlocked, append(notPermission, appmail.ErrSendRefused)},
		{"mailbox quota exceeded", byCode("ErrorQuotaExceeded"), appmail.ErrMailboxFull, append(notPermission, appmail.ErrSendBlocked, appmail.ErrSendRefused)},
		{"submission quota exceeded", byCode("ErrorSubmissionQuotaExceeded"), appmail.ErrSendBlocked, append(notPermission, appmail.ErrSendRefused)},
		{"unknown code", byCode("ErrorSomethingNew"), appmail.ErrSendRefused, append(notPermission, appmail.ErrSendBlocked, appmail.ErrSendRejected)},
		{"access denied by another code", byCode("ErrorMailboxConfiguration"), appmail.ErrSendRefused, append(notPermission, appmail.ErrSendBlocked)},
		{"http forbidden", func(*syntheticEWS, string) (int, string) { return http.StatusForbidden, refusalCanary },
			appmail.ErrSendRefused, append(notPermission, appmail.ErrSendBlocked, appmail.ErrSendRejected)},
		{"bad recipients stay a rejection", byCode("ErrorInvalidRecipients"), appmail.ErrSendRejected, append(notPermission, appmail.ErrSendBlocked, appmail.ErrSendRefused)},
		{"timeout stays unknown", byCode("ErrorTimeoutExpired"), appmail.ErrSendOutcomeUnknown, append(notPermission, appmail.ErrSendBlocked, appmail.ErrSendRefused)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var srv *syntheticEWS
			base := defaultBootstrapHandler(&srv)
			srv = newSyntheticEWS(t, profile2016, false, func(action, reqVersion, body string) (int, string) {
				switch action {
				case "CreateItem", "SendItem":
					return tc.reply(srv, action)
				case "GetItem":
					id := `Id="src-1" ChangeKey="ck-s"`
					if strings.Contains(body, `Id="draft-out-1"`) {
						id = `Id="draft-out-1" ChangeKey="ck-do"`
					}
					return http.StatusOK, srv.envelope(`<m:GetItemResponse><m:ResponseMessages>` +
						`<m:GetItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Items>` +
						`<t:Message><t:ItemId ` + id + `/><t:Subject>Project Plan</t:Subject>` +
						`<t:From><t:Mailbox><t:EmailAddress>bob@example.test</t:EmailAddress><t:RoutingType>SMTP</t:RoutingType></t:Mailbox></t:From>` +
						`<t:InternetMessageId>&lt;src1@example.test&gt;</t:InternetMessageId>` +
						`</t:Message></m:Items></m:GetItemResponseMessage></m:ResponseMessages></m:GetItemResponse>`)
				default:
					return base(action, reqVersion, body)
				}
			})
			prov, _, _, accountID := connectSyntheticProvider(t, srv, appaccount.EwsAuthBasic)

			folderID, _ := domainshared.NewFolderID("inbox-id")
			srcID, _ := domainshared.NewMessageID("src-1")
			draftID, _ := domainshared.NewMessageID("draft-out-1")
			source := domainmail.NewReplySource(domainmail.NewFolderReference(accountID, folderID), srcID)
			to, _ := domainmail.ParseRecipient("bob@example.test")
			subject, _ := domainmail.ParseSubject("Hello")
			file, _ := domainmail.NewOutgoingAttachment("f.txt", "text/plain", []byte("hi"))
			withFile, err := domainmail.NewDraft(to, subject, "Body").WithAttachments([]domainmail.OutgoingAttachment{file})
			if err != nil {
				t.Fatal(err)
			}
			recipients, _ := domainmail.NewRecipients([]domainmail.Recipient{to})
			forward := domainmail.NewForwardDraft(source, recipients, domainmail.NewPlainTextBody("FYI")).
				Compose(domainmail.NewForwardSourceText(domainmail.ForwardHeaders{}, domainmail.NewPlainTextBody("src")))

			paths := []struct {
				name   string
				action string
				run    func() error
			}{
				{"new message", "CreateItem", func() error {
					return prov.SendMail(t.Context(), accountID, domainmail.NewDraft(to, subject, "Body"))
				}},
				{"new message with attachments", "CreateItem", func() error { return prov.SendMail(t.Context(), accountID, withFile) }},
				{"reply", "CreateItem", func() error {
					return prov.ReplyToMessage(t.Context(), accountID, domainmail.NewReplyDraft(source, "Thanks"))
				}},
				{"reply all", "CreateItem", func() error {
					_, err := prov.CreateReplyAllDraft(t.Context(), accountID,
						domainmail.NewReplyAllDraft(source, shownReplyAll(t), domainmail.NewPlainTextBody("All")))
					return err
				}},
				{"forward", "CreateItem", func() error {
					_, err := prov.CreateForwardDraft(t.Context(), accountID, forward)
					return err
				}},
				{"send created draft", "SendItem", func() error { return prov.SendDraft(t.Context(), accountID, draftID) }},
			}
			for _, path := range paths {
				before := countActions(srv, path.action)
				err := path.run()
				if !errors.Is(err, tc.want) {
					t.Errorf("%s: error = %v, want %v", path.name, err, tc.want)
				}
				for _, other := range tc.not {
					if errors.Is(err, other) {
						t.Errorf("%s: error = %v, must not be %v", path.name, err, other)
					}
				}
				if errors.Is(err, appshared.ErrAccessDenied) {
					t.Errorf("%s: error = %v, must not read as a missing permission to the composer", path.name, err)
				}
				if err != nil && strings.Contains(err.Error(), refusalCanary) {
					t.Errorf("%s: the server's text reached the error: %v", path.name, err)
				}
				if got := countActions(srv, path.action) - before; got != 1 {
					t.Errorf("%s: %d %s requests, want exactly 1 and no retry", path.name, got, path.action)
				}
			}
		})
	}
}

// A refusal while reading the source is the same refusal, and nothing is dispatched.
func TestMailSend_RefusalReadingTheSourceMeansTheSame(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		status int
		body   string
		want   error
	}{
		"http forbidden": {http.StatusForbidden, refusalCanary, appmail.ErrSendRefused},
		"access denied":  {http.StatusOK, errorMessage("GetItem", "ErrorAccessDenied"), appmail.ErrSendPermissionRequired},
		"account closed": {http.StatusOK, errorMessage("GetItem", "ErrorAccountDisabled"), appmail.ErrSendBlocked},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var srv *syntheticEWS
			base := defaultBootstrapHandler(&srv)
			srv = newSyntheticEWS(t, profile2016, false, func(action, reqVersion, body string) (int, string) {
				if action == "GetItem" {
					if tc.status != http.StatusOK {
						return tc.status, tc.body
					}
					return tc.status, srv.envelope(tc.body)
				}
				return base(action, reqVersion, body)
			})
			prov, _, _, accountID := connectSyntheticProvider(t, srv, appaccount.EwsAuthBasic)
			folderID, _ := domainshared.NewFolderID("inbox-id")
			srcID, _ := domainshared.NewMessageID("src-1")
			source := domainmail.NewReplySource(domainmail.NewFolderReference(accountID, folderID), srcID)
			err := prov.ReplyToMessage(t.Context(), accountID, domainmail.NewReplyDraft(source, "Thanks"))
			if !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
			if got := countActions(srv, "CreateItem"); got != 0 {
				t.Errorf("CreateItem requests = %d, want none after a refused read", got)
			}
		})
	}
}
