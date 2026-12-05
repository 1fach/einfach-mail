package wire_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/msgraph/transport"
)

func graphRecipient(address string) string {
	return `{"emailAddress":{"address":"` + address + `"}}`
}

func replyAllRecipients(t *testing.T, to, cc []string) mail.ReplyAllRecipients {
	t.Helper()
	parse := func(values []string) []mail.Recipient {
		var out []mail.Recipient
		for _, v := range values {
			r, err := mail.ParseRecipient(v)
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, r)
		}
		return out
	}
	recipients, err := mail.NewReplyAllRecipients(parse(to), parse(cc))
	if err != nil {
		t.Fatal(err)
	}
	return recipients
}

func TestAPI_SetReplyAllDraftRecipientsPatchesExactlyTheShownSet(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		to, cc   []string
		wantBody string
	}{
		{
			name:     "To and Cc",
			to:       []string{"bob@example.test", "carol@example.test"},
			cc:       []string{"dave@example.test"},
			wantBody: `{"toRecipients":[` + graphRecipient("bob@example.test") + `,` + graphRecipient("carol@example.test") + `],"ccRecipients":[` + graphRecipient("dave@example.test") + `]}`,
		},
		{
			name:     "empty Cc clears the server's own expansion",
			to:       []string{"bob@example.test"},
			wantBody: `{"toRecipients":[` + graphRecipient("bob@example.test") + `],"ccRecipients":[]}`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var mu sync.Mutex
			var method, path, body string
			_, api := newWireTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw, _ := io.ReadAll(r.Body)
				mu.Lock()
				method, path, body = r.Method, r.URL.Path, string(raw)
				mu.Unlock()
				_, _ = w.Write([]byte(`{"id":"draft-ra-1","toRecipients":[` + strings.Join(mapGraph(tc.to), ",") + `],"ccRecipients":[` + strings.Join(mapGraph(tc.cc), ",") + `],"bccRecipients":[]}`))
			}))
			draftID, _ := shared.NewMessageID("draft-ra-1")
			if err := api.SetReplyAllDraftRecipients(context.Background(), draftID, replyAllRecipients(t, tc.to, tc.cc), syntheticToken(t)); err != nil {
				t.Fatalf("SetReplyAllDraftRecipients: %v", err)
			}
			mu.Lock()
			defer mu.Unlock()
			if method != http.MethodPatch || path != "/v1.0/me/messages/draft-ra-1" {
				t.Errorf("request = %s %s, want PATCH /v1.0/me/messages/draft-ra-1", method, path)
			}
			var got, want any
			_ = json.Unmarshal([]byte(body), &got)
			_ = json.Unmarshal([]byte(tc.wantBody), &want)
			if !jsonEqual(got, want) {
				t.Errorf("PATCH body = %s, want %s", body, tc.wantBody)
			}
		})
	}
}

func mapGraph(addresses []string) []string {
	out := make([]string, 0, len(addresses))
	for _, a := range addresses {
		out = append(out, graphRecipient(a))
	}
	return out
}

func jsonEqual(a, b any) bool {
	left, _ := json.Marshal(a)
	right, _ := json.Marshal(b)
	return string(left) == string(right)
}

func TestAPI_SetReplyAllDraftRecipientsConfirmsTheEchoedSet(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		status  int
		echo    string
		wantErr bool
		unknown bool
	}{
		{name: "case and order differences are the same set", status: 200,
			echo: `{"toRecipients":[` + graphRecipient("CAROL@example.test") + `,` + graphRecipient("Bob@example.test") + `],"ccRecipients":[],"bccRecipients":[]}`},
		{name: "a missing recipient is a mismatch", status: 200,
			echo: `{"toRecipients":[` + graphRecipient("bob@example.test") + `],"ccRecipients":[],"bccRecipients":[]}`, wantErr: true},
		{name: "a server-added recipient is a mismatch", status: 200,
			echo: `{"toRecipients":[` + graphRecipient("bob@example.test") + `,` + graphRecipient("carol@example.test") + `,` + graphRecipient("eve@example.test") + `],"ccRecipients":[],"bccRecipients":[]}`, wantErr: true},
		{name: "a recipient moved between To and Cc is a mismatch", status: 200,
			echo: `{"toRecipients":[` + graphRecipient("bob@example.test") + `],"ccRecipients":[` + graphRecipient("carol@example.test") + `]}`, wantErr: true},
		{name: "a Bcc recipient is a mismatch because reply all sets none", status: 200,
			echo: `{"toRecipients":[` + graphRecipient("bob@example.test") + `,` + graphRecipient("carol@example.test") + `],"ccRecipients":[],"bccRecipients":[` + graphRecipient("eve@example.test") + `]}`, wantErr: true},
		{name: "a missing Bcc field is a mismatch", status: 200,
			echo: `{"toRecipients":[` + graphRecipient("bob@example.test") + `,` + graphRecipient("carol@example.test") + `],"ccRecipients":[]}`, wantErr: true},
		{name: "missing recipient fields are a mismatch", status: 200, echo: `{"id":"draft-ra-1"}`, wantErr: true},
		{name: "malformed body is a failure", status: 200, echo: `not json`, wantErr: true},
		{name: "server error is uncertain", status: 503, echo: `{}`, wantErr: true, unknown: true},
		{name: "definite rejection is a failure", status: 400, echo: `{}`, wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var mu sync.Mutex
			calls := 0
			_, api := newWireTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				calls++
				mu.Unlock()
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.echo))
			}))
			draftID, _ := shared.NewMessageID("draft-ra-1")
			err := api.SetReplyAllDraftRecipients(context.Background(), draftID,
				replyAllRecipients(t, []string{"bob@example.test", "carol@example.test"}, nil), syntheticToken(t))
			if (err != nil) != tc.wantErr {
				t.Fatalf("error = %v, wantErr %v", err, tc.wantErr)
			}
			if tc.unknown && !errors.Is(err, transport.ErrMessageUpdateOutcomeUnknown) {
				t.Errorf("error = %v, want an uncertain-outcome error", err)
			}
			mu.Lock()
			defer mu.Unlock()
			if calls != 1 {
				t.Errorf("PATCH dispatched %d times, want exactly 1 (no retry)", calls)
			}
		})
	}
}

func TestAPI_ReadReplyContextFetchesAddressingWithoutWriting(t *testing.T) {
	t.Parallel()
	accID, _ := shared.NewAccountID("acc-1")
	folderID, _ := shared.NewFolderID("inbox")
	msgID, _ := shared.NewMessageID("msg-1")
	source := mail.NewReplySource(mail.NewFolderReference(accID, folderID), msgID)
	self, _ := mail.ParseRecipient("ada@example.test")

	var mu sync.Mutex
	var method, path, query string
	_, api := newWireTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		method, path, query = r.Method, r.URL.Path, r.URL.Query().Get("$select")
		mu.Unlock()
		_, _ = w.Write([]byte(`{"id":"msg-1","hasAttachments":true,
			"from":` + graphRecipient("bob@example.test") + `,
			"sender":` + graphRecipient("bot@example.test") + `,
			"replyTo":[` + graphRecipient("lists@example.test") + `],
			"toRecipients":[` + graphRecipient("ada@example.test") + `,` + graphRecipient("carol@example.test") + `,{"emailAddress":{"address":"not an address"}}],
			"ccRecipients":[` + graphRecipient("DAVE@example.test") + `]}`))
	}))

	got, err := api.ReadReplyContext(context.Background(), source, syntheticToken(t))
	if err != nil {
		t.Fatalf("ReadReplyContext: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if method != http.MethodGet || path != "/v1.0/me/messages/msg-1" {
		t.Errorf("request = %s %s", method, path)
	}
	for _, field := range []string{"from", "replyTo", "toRecipients", "ccRecipients"} {
		if !slices.Contains(strings.Split(query, ","), field) {
			t.Errorf("$select = %q is missing %q", query, field)
		}
	}
	recipients, err := got.Addressing().ReplyAll(self)
	if err != nil {
		t.Fatalf("ReplyAll: %v", err)
	}
	if to := toAddresses(recipients.To()); !slices.Equal(to, []string{"lists@example.test", "carol@example.test"}) {
		t.Errorf("To = %q (Reply-To must replace From; the malformed address is dropped)", to)
	}
	if cc := toAddresses(recipients.Cc()); !slices.Equal(cc, []string{"DAVE@example.test"}) {
		t.Errorf("Cc = %q", cc)
	}
	if got.ForwardOmitsAttachments() {
		t.Error("Graph's createForward carries attachments, so no omission notice is due")
	}
}

func TestAPI_ReadReplyContextRejectsAnotherMessage(t *testing.T) {
	t.Parallel()
	accID, _ := shared.NewAccountID("acc-1")
	folderID, _ := shared.NewFolderID("inbox")
	msgID, _ := shared.NewMessageID("msg-1")
	source := mail.NewReplySource(mail.NewFolderReference(accID, folderID), msgID)
	_, api := newWireTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"id":"someone-else","toRecipients":[]}`))
	}))
	if _, err := api.ReadReplyContext(context.Background(), source, syntheticToken(t)); err == nil {
		t.Fatal("a response for a different message ID was accepted")
	}
}

func toAddresses(list []mail.Recipient) []string {
	out := make([]string, 0, len(list))
	for _, r := range list {
		out = append(out, r.Value())
	}
	return out
}
