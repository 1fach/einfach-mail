package provider_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/msgraph/provider"
)

const (
	draftETag      = `W/"etag-1"`
	draftChangeKey = "ck-1"
	draftPath      = "/v1.0/me/messages/draft-1"
	draftOpTag     = "String {4c2a2922-972e-54f9-bf4a-21e6b6d66d82} Name EinfachMailDraftOperationId"
)

type recordedRequest struct {
	method, path, rawQuery string
	header                 http.Header
	body                   string
}

// draftGraph scripts the Graph routes a draft test needs and records every request that
// reaches them.
type draftGraph struct {
	mu       sync.Mutex
	requests []recordedRequest
	routes   map[string]func(w http.ResponseWriter, r *http.Request)
}

func (g *draftGraph) handle(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	g.mu.Lock()
	g.requests = append(g.requests, recordedRequest{r.Method, r.URL.Path, r.URL.RawQuery, r.Header.Clone(), string(body)})
	route := g.routes[r.Method+" "+r.URL.Path]
	g.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if route == nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	route(w, r)
}

func (g *draftGraph) seen(method, path string) []recordedRequest {
	g.mu.Lock()
	defer g.mu.Unlock()
	var out []recordedRequest
	for _, r := range g.requests {
		if r.method == method && r.path == path {
			out = append(out, r)
		}
	}
	return out
}

func respond(status int, body string) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}
}

func draftJSON(overrides map[string]any) string {
	message := map[string]any{
		"@odata.etag":    draftETag,
		"id":             "draft-1",
		"changeKey":      draftChangeKey,
		"subject":        "Synthetic subject",
		"body":           map[string]any{"contentType": "text", "content": "Synthetic body"},
		"toRecipients":   []any{recipientJSON("bob@example.test")},
		"ccRecipients":   []any{},
		"bccRecipients":  []any{},
		"from":           recipientJSON("ada@example.test"),
		"isDraft":        true,
		"hasAttachments": false,
		"attachments":    []any{},
	}
	for key, value := range overrides {
		if value == nil {
			delete(message, key)
			continue
		}
		message[key] = value
	}
	encoded, err := json.Marshal(message)
	if err != nil {
		panic(err)
	}
	return string(encoded)
}

func recipientJSON(address string) map[string]any {
	return map[string]any{"emailAddress": map[string]any{"address": address, "name": "Synthetic Name"}}
}

func newDraftProvider(t *testing.T, routes map[string]func(http.ResponseWriter, *http.Request)) (*provider.Provider, shared.AccountID, *draftGraph) {
	t.Helper()
	graph := &draftGraph{routes: routes}
	p, accountID := connectWithMux(t, graph.handle, nil)
	return p, accountID, graph
}

func mustRecipient(t *testing.T, address string) domainmail.Recipient {
	t.Helper()
	recipient, err := domainmail.ParseRecipient(address)
	if err != nil {
		t.Fatal(err)
	}
	return recipient
}

func draftContent(t *testing.T, subject, body string, to ...string) domainmail.DraftContent {
	t.Helper()
	var recipients []domainmail.Recipient
	for _, address := range to {
		recipients = append(recipients, mustRecipient(t, address))
	}
	content, err := domainmail.NewDraftContent(recipients, nil, nil, subject, domainmail.NewPlainOutgoingBody(body), shared.Some(mustRecipient(t, "ada@example.test")))
	if err != nil {
		t.Fatal(err)
	}
	return content
}

// heldDraft is the draft the composer holds, at the version draftJSON serves.
func heldDraft(t *testing.T, accountID shared.AccountID, changeKey string) domainmail.VersionedServerDraft {
	t.Helper()
	version, err := domainmail.NewDraftVersion(changeKey)
	if err != nil {
		t.Fatal(err)
	}
	id, err := shared.NewMessageID("draft-1")
	if err != nil {
		t.Fatal(err)
	}
	draft, err := domainmail.NewVersionedServerDraft(accountID, id, version, draftContent(t, "Synthetic subject", "Synthetic body", "bob@example.test"))
	if err != nil {
		t.Fatal(err)
	}
	return draft
}

func TestProvider_CreateServerDraftSendsOneTaggedPostAndConfirmsTheEcho(t *testing.T) {
	t.Parallel()
	operationID := domainmail.NewDraftOperationID()
	content := draftContent(t, "Synthetic subject", "Synthetic body", "bob@example.test")
	p, accountID, graph := newDraftProvider(t, map[string]func(http.ResponseWriter, *http.Request){
		"POST /v1.0/me/messages": respond(http.StatusCreated, draftJSON(map[string]any{
			"singleValueExtendedProperties": []any{map[string]any{"id": draftOpTag, "value": operationID.UUID().String()}},
		})),
	})

	draft, err := p.CreateServerDraft(context.Background(), accountID, operationID, content, nil)
	if err != nil {
		t.Fatalf("CreateServerDraft() error = %v", err)
	}
	if draft.MessageID().Value() != "draft-1" || draft.Version().Value() != draftChangeKey || !draft.Content().Equal(content) {
		t.Errorf("draft = %v, want the server's draft at its change key", draft)
	}
	requests := graph.seen(http.MethodPost, "/v1.0/me/messages")
	if len(requests) != 1 {
		t.Fatalf("create requests = %d, want 1", len(requests))
	}
	request := requests[0]
	if got := request.header.Get("Prefer"); got != `IdType="ImmutableId", outlook.allow-unsafe-html` {
		t.Errorf("Prefer = %q, want the immutable id preference", got)
	}
	if got := request.header.Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type = %q", got)
	}
	var sent struct {
		Subject string `json:"subject"`
		Body    struct {
			ContentType string `json:"contentType"`
			Content     string `json:"content"`
		} `json:"body"`
		To   []map[string]map[string]string `json:"toRecipients"`
		Cc   []any                          `json:"ccRecipients"`
		Bcc  []any                          `json:"bccRecipients"`
		From map[string]map[string]string   `json:"from"`
		Tags []map[string]string            `json:"singleValueExtendedProperties"`
	}
	if err := json.Unmarshal([]byte(request.body), &sent); err != nil {
		t.Fatal(err)
	}
	if sent.Subject != "Synthetic subject" || sent.Body.ContentType != "Text" || sent.Body.Content != "Synthetic body" ||
		len(sent.To) != 1 || sent.To[0]["emailAddress"]["address"] != "bob@example.test" ||
		sent.Cc == nil || len(sent.Cc) != 0 || sent.Bcc == nil || len(sent.Bcc) != 0 ||
		sent.From["emailAddress"]["address"] != "ada@example.test" {
		t.Errorf("request body = %s", request.body)
	}
	if len(sent.Tags) != 1 || sent.Tags[0]["id"] != draftOpTag || sent.Tags[0]["value"] != operationID.UUID().String() {
		t.Errorf("the draft is not tagged with the operation: %s", request.body)
	}
}

func TestProvider_CreateServerDraftOutcomes(t *testing.T) {
	t.Parallel()
	operationID := domainmail.NewDraftOperationID()
	content := draftContent(t, "Synthetic subject", "Synthetic body", "bob@example.test")
	for name, tc := range map[string]struct {
		status int
		body   string
		want   error
	}{
		"rejected":                 {http.StatusBadRequest, `{}`, appmail.ErrDraftSaveRejected},
		"sender refused":           {http.StatusForbidden, `{"error":{"code":"ErrorSendAsDenied","message":"x"}}`, appmail.ErrSenderRejected},
		"permission missing":       {http.StatusForbidden, `{"error":{"code":"ErrorAccessDenied","message":"x"}}`, appshared.ErrAccessDenied},
		"account blocked":          {http.StatusForbidden, `{"error":{"code":"ErrorAccountSuspend","message":"x"}}`, appmail.ErrSendBlocked},
		"mailbox full":             {http.StatusForbidden, `{"error":{"code":"ErrorQuotaExceeded","message":"x"}}`, appmail.ErrMailboxFull},
		"mailbox full on a 400":    {http.StatusBadRequest, `{"error":{"code":"ErrorQuotaExceeded","message":"x"}}`, appmail.ErrMailboxFull},
		"unknown refusal":          {http.StatusForbidden, ``, appmail.ErrSendRefused},
		"timeout":                  {http.StatusRequestTimeout, ``, appmail.ErrDraftSaveOutcomeUnknown},
		"conflict":                 {http.StatusConflict, ``, appmail.ErrDraftSaveOutcomeUnknown},
		"server error":             {http.StatusInternalServerError, ``, appmail.ErrDraftSaveOutcomeUnknown},
		"redirect":                 {http.StatusFound, ``, appmail.ErrDraftSaveOutcomeUnknown},
		"unexpected success code":  {http.StatusOK, draftJSON(nil), appmail.ErrDraftSaveOutcomeUnknown},
		"unreadable created body":  {http.StatusCreated, `not json`, appmail.ErrDraftSaveOutcomeUnknown},
		"created message mismatch": {http.StatusCreated, draftJSON(map[string]any{"subject": "Another subject"}), appmail.ErrDraftSaveOutcomeUnknown},
		"created but not a draft":  {http.StatusCreated, draftJSON(map[string]any{"isDraft": false}), appmail.ErrDraftSaveOutcomeUnknown},
		"another operation's tag": {http.StatusCreated, draftJSON(map[string]any{
			"singleValueExtendedProperties": []any{map[string]any{"id": draftOpTag, "value": domainmail.NewDraftOperationID().UUID().String()}},
		}), appmail.ErrDraftSaveOutcomeUnknown},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p, accountID, graph := newDraftProvider(t, map[string]func(http.ResponseWriter, *http.Request){
				"POST /v1.0/me/messages": respond(tc.status, tc.body),
			})
			_, err := p.CreateServerDraft(context.Background(), accountID, operationID, content, nil)
			if !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
			if got := len(graph.seen(http.MethodPost, "/v1.0/me/messages")); got != 1 {
				t.Errorf("create requests = %d, want 1: an uncertain create is never retried", got)
			}
		})
	}
}

func TestProvider_LoadServerDraftEnforcesTheEditableRules(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		overrides map[string]any
		want      error
	}{
		"editable text draft":       {nil, nil},
		"empty html body":           {map[string]any{"body": map[string]any{"contentType": "html", "content": " \n"}}, nil},
		"no subject":                {map[string]any{"subject": nil}, nil},
		"not a draft":               {map[string]any{"isDraft": false}, appmail.ErrDraftNotEditable},
		"draft flag missing":        {map[string]any{"isDraft": nil}, appmail.ErrDraftNotEditable},
		"has attachments":           {map[string]any{"hasAttachments": true}, appmail.ErrDraftNotEditable},
		"attachment flag missing":   {map[string]any{"hasAttachments": nil}, appmail.ErrDraftNotEditable},
		"html body":                 {map[string]any{"body": map[string]any{"contentType": "html", "content": "<p>Formatted</p>"}}, nil},
		"unknown body type":         {map[string]any{"body": map[string]any{"contentType": "rtf", "content": "x"}}, appmail.ErrDraftNotEditable},
		"unparsable recipient":      {map[string]any{"toRecipients": []any{recipientJSON("not an address")}}, appmail.ErrDraftNotEditable},
		"recipient without address": {map[string]any{"ccRecipients": []any{map[string]any{"emailAddress": map[string]any{}}}}, appmail.ErrDraftNotEditable},
		"unparsable sender":         {map[string]any{"from": recipientJSON("also not an address")}, appmail.ErrDraftNotEditable},
		"recipient list missing":    {map[string]any{"bccRecipients": nil}, appshared.ErrInvalidResponse},
		"body missing":              {map[string]any{"body": nil}, appshared.ErrInvalidResponse},
		"change key missing":        {map[string]any{"changeKey": nil}, appshared.ErrInvalidResponse},
		"another message":           {map[string]any{"id": "another-draft"}, appshared.ErrInvalidResponse},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p, accountID, graph := newDraftProvider(t, map[string]func(http.ResponseWriter, *http.Request){
				"GET " + draftPath: respond(http.StatusOK, draftJSON(tc.overrides)),
			})
			id, _ := shared.NewMessageID("draft-1")
			draft, err := p.LoadServerDraft(context.Background(), accountID, id)
			if tc.want != nil {
				if !errors.Is(err, tc.want) {
					t.Fatalf("error = %v, want %v", err, tc.want)
				}
				return
			}
			if err != nil {
				t.Fatalf("LoadServerDraft() error = %v", err)
			}
			if draft.Version().Value() != draftChangeKey || draft.AccountID() != accountID {
				t.Errorf("draft = %v", draft)
			}
			if name == "html body" && (!draft.Content().Body().IsHTML() || draft.Content().Body().HTML() != "<p>Formatted</p>") {
				t.Errorf("body = %q, want the server's HTML unchanged for the application to check", draft.Content().Body().HTML())
			}
			requests := graph.seen(http.MethodGet, draftPath)
			if len(requests) != 1 || requests[0].header.Get("Prefer") != `IdType="ImmutableId", outlook.allow-unsafe-html` {
				t.Fatalf("reads = %+v, want one with the immutable id preference", requests)
			}
			for _, part := range []string{"%24select=id", "changeKey", "singleValueExtendedProperties"} {
				if !strings.Contains(strings.ReplaceAll(requests[0].rawQuery, "$", "%24"), part) && !strings.Contains(requests[0].rawQuery, part) {
					t.Errorf("query %q lacks %q", requests[0].rawQuery, part)
				}
			}
		})
	}
	t.Run("a draft that is gone is a conflict", func(t *testing.T) {
		t.Parallel()
		p, accountID, _ := newDraftProvider(t, nil)
		id, _ := shared.NewMessageID("draft-1")
		if _, err := p.LoadServerDraft(context.Background(), accountID, id); !errors.Is(err, appmail.ErrDraftChanged) {
			t.Fatalf("error = %v, want ErrDraftChanged", err)
		}
	})
}

func TestProvider_UpdateServerDraftReadsThenPatchesUnderIfMatch(t *testing.T) {
	t.Parallel()
	updatedJSON := draftJSON(map[string]any{
		"@odata.etag": `W/"etag-2"`, "changeKey": "ck-2",
		"subject": "New subject", "toRecipients": []any{recipientJSON("bob@example.test"), recipientJSON("eve@example.test")},
	})
	p, accountID, graph := newDraftProvider(t, map[string]func(http.ResponseWriter, *http.Request){
		"GET " + draftPath:   respond(http.StatusOK, draftJSON(nil)),
		"PATCH " + draftPath: respond(http.StatusOK, updatedJSON),
	})
	held := heldDraft(t, accountID, draftChangeKey)
	updated := draftContent(t, "New subject", "Synthetic body", "bob@example.test", "eve@example.test")
	update, err := domainmail.NewDraftUpdate(held, updated)
	if err != nil {
		t.Fatal(err)
	}

	draft, err := p.UpdateServerDraft(context.Background(), accountID, update)
	if err != nil {
		t.Fatalf("UpdateServerDraft() error = %v", err)
	}
	if draft.Version().Value() != "ck-2" || !draft.Content().Equal(updated) {
		t.Errorf("draft = %v, want the confirmed update", draft)
	}
	patches := graph.seen(http.MethodPatch, draftPath)
	if len(patches) != 1 {
		t.Fatalf("PATCH requests = %d, want 1", len(patches))
	}
	if got := patches[0].header.Get("If-Match"); got != draftETag {
		t.Errorf("If-Match = %q, want the etag of the preflight read %q", got, draftETag)
	}
	reads := graph.seen(http.MethodGet, draftPath)
	for _, r := range append(reads, patches[0]) {
		if got := r.header.Get("Prefer"); got != `IdType="ImmutableId", outlook.allow-unsafe-html` {
			t.Errorf("%s Prefer = %q, want the unfiltered draft HTML", r.method, got)
		}
	}
	var sent map[string]json.RawMessage
	if err := json.Unmarshal([]byte(patches[0].body), &sent); err != nil {
		t.Fatal(err)
	}
	if _, ok := sent["subject"]; !ok {
		t.Errorf("the changed subject was not sent: %s", patches[0].body)
	}
	if _, ok := sent["toRecipients"]; !ok {
		t.Errorf("the changed recipients were not sent: %s", patches[0].body)
	}
	for _, key := range []string{"body", "ccRecipients", "bccRecipients", "from"} {
		if _, ok := sent[key]; ok {
			t.Errorf("unchanged field %q was sent: %s", key, patches[0].body)
		}
	}
}

func TestProvider_UpdateServerDraftClearsAnEmptiedListWithAnEmptyArray(t *testing.T) {
	t.Parallel()
	p, accountID, graph := newDraftProvider(t, map[string]func(http.ResponseWriter, *http.Request){
		"GET " + draftPath:   respond(http.StatusOK, draftJSON(nil)),
		"PATCH " + draftPath: respond(http.StatusOK, draftJSON(map[string]any{"changeKey": "ck-2", "toRecipients": []any{}})),
	})
	update, err := domainmail.NewDraftUpdate(heldDraft(t, accountID, draftChangeKey), draftContent(t, "Synthetic subject", "Synthetic body"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpdateServerDraft(context.Background(), accountID, update); err != nil {
		t.Fatalf("UpdateServerDraft() error = %v", err)
	}
	if body := graph.seen(http.MethodPatch, draftPath)[0].body; body != `{"toRecipients":[]}` {
		t.Errorf("PATCH body = %s, want only the emptied list", body)
	}
}

func TestProvider_UpdateServerDraftOutcomes(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		read        func(http.ResponseWriter, *http.Request)
		patch       func(http.ResponseWriter, *http.Request)
		want        error
		wantPatches int
	}{
		"stale change key refuses before writing": {
			respond(http.StatusOK, draftJSON(map[string]any{"changeKey": "ck-other"})), nil, appmail.ErrDraftChanged, 0},
		"draft deleted elsewhere": {
			respond(http.StatusNotFound, `{}`), nil, appmail.ErrDraftChanged, 0},
		"draft gained an attachment": {
			respond(http.StatusOK, draftJSON(map[string]any{"hasAttachments": true})), nil, appmail.ErrDraftNotEditable, 0},
		"precondition failed": {
			nil, respond(http.StatusPreconditionFailed, `{}`), appmail.ErrDraftChanged, 1},
		"gone at write time": {
			nil, respond(http.StatusNotFound, `{}`), appmail.ErrDraftChanged, 1},
		"rejected": {
			nil, respond(http.StatusBadRequest, `{}`), appmail.ErrDraftSaveRejected, 1},
		"sender refused": {
			nil, respond(http.StatusForbidden, `{"error":{"code":"ErrorInvalidSender","message":"x"}}`), appmail.ErrSenderRejected, 1},
		"server error": {
			nil, respond(http.StatusInternalServerError, ``), appmail.ErrDraftSaveOutcomeUnknown, 1},
		"timeout": {
			nil, respond(http.StatusRequestTimeout, ``), appmail.ErrDraftSaveOutcomeUnknown, 1},
		"echo differs": {
			nil, respond(http.StatusOK, draftJSON(map[string]any{"subject": "Another subject"})), appmail.ErrDraftSaveOutcomeUnknown, 1},
		"echo is another message": {
			nil, respond(http.StatusOK, draftJSON(map[string]any{"id": "another-draft", "subject": "New subject"})), appmail.ErrDraftSaveOutcomeUnknown, 1},
		"204 is not the documented answer": {
			nil, respond(http.StatusNoContent, ``), appmail.ErrDraftSaveOutcomeUnknown, 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			read := tc.read
			if read == nil {
				read = respond(http.StatusOK, draftJSON(nil))
			}
			routes := map[string]func(http.ResponseWriter, *http.Request){"GET " + draftPath: read}
			if tc.patch != nil {
				routes["PATCH "+draftPath] = tc.patch
			}
			p, accountID, graph := newDraftProvider(t, routes)
			update, err := domainmail.NewDraftUpdate(heldDraft(t, accountID, draftChangeKey), draftContent(t, "New subject", "Synthetic body", "bob@example.test"))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := p.UpdateServerDraft(context.Background(), accountID, update); !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
			if got := len(graph.seen(http.MethodPatch, draftPath)); got != tc.wantPatches {
				t.Errorf("PATCH requests = %d, want %d: a draft write is never retried", got, tc.wantPatches)
			}
		})
	}
}

func TestProvider_UpdateServerDraftRefusesADraftOfAnotherAccount(t *testing.T) {
	t.Parallel()
	p, accountID, graph := newDraftProvider(t, nil)
	other, err := shared.NewAccountID("another-account")
	if err != nil {
		t.Fatal(err)
	}
	update, err := domainmail.NewDraftUpdate(heldDraft(t, other, draftChangeKey), draftContent(t, "New subject", "Synthetic body", "bob@example.test"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpdateServerDraft(context.Background(), accountID, update); !errors.Is(err, appshared.ErrAccountMismatch) {
		t.Fatalf("error = %v, want ErrAccountMismatch", err)
	}
	if len(graph.requests) != 0 {
		t.Errorf("requests = %d, want none", len(graph.requests))
	}
}

func TestProvider_DiscardServerDraft(t *testing.T) {
	t.Parallel()
	version := func(key string) domainmail.DraftVersion {
		v, err := domainmail.NewDraftVersion(key)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	id, _ := shared.NewMessageID("draft-1")
	for name, tc := range map[string]struct {
		read        func(http.ResponseWriter, *http.Request)
		del         func(http.ResponseWriter, *http.Request)
		held        string
		want        error
		wantDeletes int
	}{
		"deleted":               {nil, respond(http.StatusNoContent, ``), draftChangeKey, nil, 1},
		"stale change key":      {nil, nil, "ck-old", appmail.ErrDraftChanged, 0},
		"already gone":          {respond(http.StatusNotFound, `{}`), nil, draftChangeKey, appmail.ErrDraftChanged, 0},
		"missing etag":          {respond(http.StatusOK, draftJSON(map[string]any{"@odata.etag": nil})), nil, draftChangeKey, appshared.ErrInvalidResponse, 0},
		"malformed etag":        {respond(http.StatusOK, draftJSON(map[string]any{"@odata.etag": "no quotes"})), nil, draftChangeKey, appshared.ErrInvalidResponse, 0},
		"header-injected etag":  {respond(http.StatusOK, draftJSON(map[string]any{"@odata.etag": "W/\"a\"\r\nX: y"})), nil, draftChangeKey, appshared.ErrInvalidResponse, 0},
		"precondition failed":   {nil, respond(http.StatusPreconditionFailed, ``), draftChangeKey, appmail.ErrDraftChanged, 1},
		"gone at delete time":   {nil, respond(http.StatusNotFound, ``), draftChangeKey, appmail.ErrDraftChanged, 1},
		"rejected":              {nil, respond(http.StatusBadRequest, ``), draftChangeKey, appmail.ErrDraftDiscardRejected, 1},
		"permission missing":    {nil, respond(http.StatusForbidden, ``), draftChangeKey, appshared.ErrAccessDenied, 1},
		"server error":          {nil, respond(http.StatusBadGateway, ``), draftChangeKey, appmail.ErrDraftDiscardOutcomeUnknown, 1},
		"conflict":              {nil, respond(http.StatusConflict, ``), draftChangeKey, appmail.ErrDraftDiscardOutcomeUnknown, 1},
		"200 is not documented": {nil, respond(http.StatusOK, `{}`), draftChangeKey, appmail.ErrDraftDiscardOutcomeUnknown, 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			read := tc.read
			if read == nil {
				read = respond(http.StatusOK, draftJSON(nil))
			}
			routes := map[string]func(http.ResponseWriter, *http.Request){"GET " + draftPath: read}
			if tc.del != nil {
				routes["DELETE "+draftPath] = tc.del
			}
			p, accountID, graph := newDraftProvider(t, routes)
			err := p.DiscardServerDraft(context.Background(), accountID, id, version(tc.held))
			if !errors.Is(err, tc.want) || (tc.want == nil && err != nil) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
			deletes := graph.seen(http.MethodDelete, draftPath)
			if len(deletes) != tc.wantDeletes {
				t.Fatalf("DELETE requests = %d, want %d", len(deletes), tc.wantDeletes)
			}
			if tc.wantDeletes == 1 && deletes[0].header.Get("If-Match") != draftETag {
				t.Errorf("If-Match = %q, want %q", deletes[0].header.Get("If-Match"), draftETag)
			}
		})
	}
}

func TestProvider_SendSavedDraft(t *testing.T) {
	t.Parallel()
	sendPath := draftPath + "/send"
	for name, tc := range map[string]struct {
		read      func(http.ResponseWriter, *http.Request)
		send      func(http.ResponseWriter, *http.Request)
		want      error
		wantSends int
	}{
		"accepted":                {nil, respond(http.StatusAccepted, ``), nil, 1},
		"stale change key":        {respond(http.StatusOK, draftJSON(map[string]any{"changeKey": "ck-other"})), nil, appmail.ErrDraftChanged, 0},
		"already gone":            {respond(http.StatusNotFound, `{}`), nil, appmail.ErrDraftChanged, 0},
		"draft gained attachment": {respond(http.StatusOK, draftJSON(map[string]any{"hasAttachments": true})), nil, appmail.ErrDraftNotEditable, 0},
		"rejected":                {nil, respond(http.StatusBadRequest, ``), appmail.ErrSendRejected, 1},
		"sender refused":          {nil, respond(http.StatusForbidden, `{"error":{"code":"ErrorSendAsDenied","message":"x"}}`), appmail.ErrSenderRejected, 1},
		"permission missing":      {nil, respond(http.StatusForbidden, `{"error":{"code":"ErrorAccessDenied","message":"x"}}`), appmail.ErrSendPermissionRequired, 1},
		"account blocked":         {nil, respond(http.StatusForbidden, `{"error":{"code":"ErrorAccountSuspend","message":"x"}}`), appmail.ErrSendBlocked, 1},
		"mailbox full":            {nil, respond(http.StatusForbidden, `{"error":{"code":"ErrorQuotaExceeded","message":"x"}}`), appmail.ErrMailboxFull, 1},
		"unknown refusal":         {nil, respond(http.StatusForbidden, ``), appmail.ErrSendRefused, 1},
		"server error":            {nil, respond(http.StatusInternalServerError, ``), appmail.ErrSendOutcomeUnknown, 1},
		"accepted with a body":    {nil, respond(http.StatusAccepted, `{}`), appmail.ErrSendOutcomeUnknown, 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			read := tc.read
			if read == nil {
				read = respond(http.StatusOK, draftJSON(nil))
			}
			routes := map[string]func(http.ResponseWriter, *http.Request){"GET " + draftPath: read}
			if tc.send != nil {
				routes["POST "+sendPath] = tc.send
			}
			p, accountID, graph := newDraftProvider(t, routes)
			err := p.SendSavedDraft(context.Background(), accountID, heldDraft(t, accountID, draftChangeKey))
			if !errors.Is(err, tc.want) || (tc.want == nil && err != nil) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
			sends := graph.seen(http.MethodPost, sendPath)
			if len(sends) != tc.wantSends {
				t.Fatalf("send requests = %d, want %d: a send is never retried", len(sends), tc.wantSends)
			}
			if tc.wantSends == 1 && sends[0].body != "" {
				t.Errorf("send body = %q, want none", sends[0].body)
			}
		})
	}
	t.Run("another account's draft never reaches Graph", func(t *testing.T) {
		t.Parallel()
		p, accountID, graph := newDraftProvider(t, nil)
		other, _ := shared.NewAccountID("another-account")
		if err := p.SendSavedDraft(context.Background(), accountID, heldDraft(t, other, draftChangeKey)); !errors.Is(err, appshared.ErrAccountMismatch) {
			t.Fatalf("error = %v, want ErrAccountMismatch", err)
		}
		if len(graph.requests) != 0 {
			t.Errorf("requests = %d, want none", len(graph.requests))
		}
	})
}

func TestProvider_RecoverServerDraftCreation(t *testing.T) {
	t.Parallel()
	operationID := domainmail.NewDraftOperationID()
	tagged := func(id domainmail.DraftOperationID) string {
		return draftJSON(map[string]any{
			"singleValueExtendedProperties": []any{map[string]any{"id": draftOpTag, "value": id.UUID().String()}},
		})
	}
	listPath := "/v1.0/me/mailFolders/drafts/messages"
	for name, tc := range map[string]struct {
		status int
		body   string
		want   error
	}{
		"one match":           {http.StatusOK, `{"value":[` + tagged(operationID) + `]}`, nil},
		"no match":            {http.StatusOK, `{"value":[]}`, appmail.ErrDraftCreationNotFound},
		"two matches":         {http.StatusOK, `{"value":[` + tagged(operationID) + `,` + tagged(operationID) + `]}`, appmail.ErrDraftSaveOutcomeUnknown},
		"more pages":          {http.StatusOK, `{"value":[],"@odata.nextLink":"https://graph.microsoft.com/v1.0/x"}`, appmail.ErrDraftSaveOutcomeUnknown},
		"filter was ignored":  {http.StatusOK, `{"value":[` + tagged(domainmail.NewDraftOperationID()) + `]}`, appmail.ErrDraftSaveOutcomeUnknown},
		"match without a tag": {http.StatusOK, `{"value":[` + draftJSON(nil) + `]}`, appmail.ErrDraftSaveOutcomeUnknown},
		"match not editable":  {http.StatusOK, `{"value":[` + draftJSON(map[string]any{"hasAttachments": true}) + `]}`, appmail.ErrDraftSaveOutcomeUnknown},
		"unreadable page":     {http.StatusOK, `not json`, appmail.ErrDraftSaveOutcomeUnknown},
		"page without value":  {http.StatusOK, `{}`, appmail.ErrDraftSaveOutcomeUnknown},
		"lookup failed":       {http.StatusInternalServerError, ``, appshared.ErrServiceUnavailable},
		"permission missing":  {http.StatusForbidden, ``, appshared.ErrAccessDenied},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p, accountID, graph := newDraftProvider(t, map[string]func(http.ResponseWriter, *http.Request){
				"GET " + listPath: respond(tc.status, tc.body),
			})
			draft, err := p.RecoverServerDraftCreation(context.Background(), accountID, operationID)
			if !errors.Is(err, tc.want) || (tc.want == nil && err != nil) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
			if tc.want == nil && draft.MessageID().Value() != "draft-1" {
				t.Errorf("draft = %v", draft)
			}
			requests := graph.seen(http.MethodGet, listPath)
			if len(requests) != 1 {
				t.Fatalf("lookups = %d, want 1", len(requests))
			}
			if got := requests[0].header.Get("Prefer"); got != `IdType="ImmutableId", outlook.allow-unsafe-html` {
				t.Errorf("Prefer = %q, want the unfiltered draft HTML", got)
			}
			for _, part := range []string{operationID.UUID().String(), "top=2"} {
				if !strings.Contains(requests[0].rawQuery, part) {
					t.Errorf("query %q lacks %q", requests[0].rawQuery, part)
				}
			}
		})
	}
}

func TestProvider_DraftWritesNeedTheAccountTheyNameAndNoRequestWithoutIt(t *testing.T) {
	t.Parallel()
	p, _, graph := newDraftProvider(t, nil)
	other, _ := shared.NewAccountID("another-account")
	id, _ := shared.NewMessageID("draft-1")
	if _, err := p.LoadServerDraft(context.Background(), other, id); err == nil {
		t.Error("LoadServerDraft succeeded for an account the provider is not signed in to")
	}
	if len(graph.seen(http.MethodGet, draftPath)) != 0 {
		t.Error("a draft was read for another account")
	}
}

// graphHTMLDocument is the document Graph returns for an HTML body, as documented for
// POST /me/messages.
func graphHTMLDocument(fragment string) string {
	return "<html>\r\n<head>\r\n<meta http-equiv=\"Content-Type\" content=\"text/html; charset=utf-8\">\r\n" +
		"<meta content=\"text/html; charset=us-ascii\">\r\n</head>\r\n<body>\r\n" + fragment + "\r\n</body>\r\n</html>\r\n"
}

func withHTMLBody(t *testing.T, content domainmail.DraftContent, html string) domainmail.DraftContent {
	t.Helper()
	body, err := domainmail.NewHTMLOutgoingBody(html, "")
	if err != nil {
		t.Fatal(err)
	}
	return content.WithBody(body)
}

func TestProvider_HTMLDraftsSendHTMLAndPassTheServerDocumentUp(t *testing.T) {
	t.Parallel()
	const fragment = "<p><b>Synthetic</b> body</p>"
	operationID := domainmail.NewDraftOperationID()
	htmlBody := map[string]any{"contentType": "html", "content": graphHTMLDocument(fragment)}
	p, accountID, graph := newDraftProvider(t, map[string]func(http.ResponseWriter, *http.Request){
		"POST /v1.0/me/messages": respond(http.StatusCreated, draftJSON(map[string]any{
			"body":                          htmlBody,
			"singleValueExtendedProperties": []any{map[string]any{"id": draftOpTag, "value": operationID.UUID().String()}},
		})),
		"GET " + draftPath:   respond(http.StatusOK, draftJSON(nil)),
		"PATCH " + draftPath: respond(http.StatusOK, draftJSON(map[string]any{"body": htmlBody})),
	})
	sentBody := func(raw string) map[string]string {
		var sent struct {
			Body map[string]string `json:"body"`
		}
		if err := json.Unmarshal([]byte(raw), &sent); err != nil {
			t.Fatal(err)
		}
		return sent.Body
	}
	content := withHTMLBody(t, draftContent(t, "Synthetic subject", "", "bob@example.test"), fragment)

	created, err := p.CreateServerDraft(context.Background(), accountID, operationID, content, nil)
	if err != nil {
		t.Fatalf("CreateServerDraft() error = %v", err)
	}
	if body := created.Content().Body(); !body.IsHTML() || body.HTML() != graphHTMLDocument(fragment) {
		t.Errorf("created body = %q, want the server's document for the application to check", body.HTML())
	}
	creates := graph.seen(http.MethodPost, "/v1.0/me/messages")
	if len(creates) != 1 {
		t.Fatalf("create requests = %d, want 1", len(creates))
	}
	if got := sentBody(creates[0].body); got["contentType"] != "HTML" || got["content"] != fragment {
		t.Errorf("create body = %v, want the HTML fragment", got)
	}

	update, err := domainmail.NewDraftUpdate(heldDraft(t, accountID, draftChangeKey), content)
	if err != nil {
		t.Fatal(err)
	}
	draft, err := p.UpdateServerDraft(context.Background(), accountID, update)
	if err != nil {
		t.Fatalf("UpdateServerDraft() error = %v", err)
	}
	patches := graph.seen(http.MethodPatch, draftPath)
	if len(patches) != 1 {
		t.Fatalf("PATCH requests = %d, want 1", len(patches))
	}
	if got := sentBody(patches[0].body); got["contentType"] != "HTML" || got["content"] != fragment {
		t.Errorf("PATCH body = %v, want the HTML fragment", got)
	}
	if body := draft.Content().Body(); !body.IsHTML() || body.HTML() != graphHTMLDocument(fragment) {
		t.Errorf("confirmed body = %q, want the server's document for the application to check", body.HTML())
	}
}

// TestProvider_UpdateServerDraftSendsTheBodyWhenOnlyTheFormatChanged pins that
// a switch between plain text and HTML with the same text is a body change the
// PATCH carries.
func TestProvider_UpdateServerDraftSendsTheBodyWhenOnlyTheFormatChanged(t *testing.T) {
	t.Parallel()
	plain := draftContent(t, "Synthetic subject", "Synthetic body", "bob@example.test")
	html, err := domainmail.NewHTMLOutgoingBody("<p>Synthetic body</p>", "Synthetic body")
	if err != nil {
		t.Fatal(err)
	}
	formatted := plain.WithBody(html)
	for name, tc := range map[string]struct {
		held, updated domainmail.DraftContent
		wantType      string
		serverBody    map[string]any
	}{
		"plain to HTML": {plain, formatted, "HTML", map[string]any{"contentType": "text", "content": "Synthetic body"}},
		"HTML to plain": {formatted, plain, "Text", map[string]any{"contentType": "html", "content": "<p>Synthetic body</p>"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p, accountID, graph := newDraftProvider(t, map[string]func(http.ResponseWriter, *http.Request){
				"GET " + draftPath:   respond(http.StatusOK, draftJSON(map[string]any{"body": tc.serverBody})),
				"PATCH " + draftPath: respond(http.StatusOK, draftJSON(map[string]any{"changeKey": "ck-2"})),
			})
			version, err := domainmail.NewDraftVersion(draftChangeKey)
			if err != nil {
				t.Fatal(err)
			}
			id, err := shared.NewMessageID("draft-1")
			if err != nil {
				t.Fatal(err)
			}
			held, err := domainmail.NewVersionedServerDraft(accountID, id, version, tc.held)
			if err != nil {
				t.Fatal(err)
			}
			update, err := domainmail.NewDraftUpdate(held, tc.updated)
			if err != nil {
				t.Fatal(err)
			}
			_, _ = p.UpdateServerDraft(context.Background(), accountID, update)
			patches := graph.seen(http.MethodPatch, draftPath)
			if len(patches) != 1 {
				t.Fatalf("PATCH requests = %d, want 1", len(patches))
			}
			var sent struct {
				Body map[string]string `json:"body"`
			}
			if err := json.Unmarshal([]byte(patches[0].body), &sent); err != nil {
				t.Fatal(err)
			}
			if sent.Body["contentType"] != tc.wantType {
				t.Errorf("PATCH body = %s, want the body as %s", patches[0].body, tc.wantType)
			}
		})
	}
}
