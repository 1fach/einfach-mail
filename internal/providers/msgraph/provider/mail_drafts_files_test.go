package provider_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	appmail "einfach-mail/internal/application/mail"
	domainmail "einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
)

const attachmentsPath = draftPath + "/attachments"

func fileJSON(kind, id, name string, size int, inline bool) map[string]any {
	return map[string]any{
		"@odata.type": kind, "id": id, "name": name, "contentType": "text/plain", "size": size, "isInline": inline,
	}
}

func draftWithFilesJSON(files ...map[string]any) string {
	list := make([]any, 0, len(files))
	for _, file := range files {
		list = append(list, file)
	}
	return draftJSON(map[string]any{"hasAttachments": len(files) > 0, "attachments": list})
}

const fileKind = "#microsoft.graph.fileAttachment"

func outgoingFile(t *testing.T, name, data string) domainmail.OutgoingAttachment {
	t.Helper()
	file, err := domainmail.NewOutgoingAttachment(name, "text/plain", []byte(data))
	if err != nil {
		t.Fatal(err)
	}
	return file
}

func TestProvider_LoadServerDraftShowsItsFilesAndRefusesWhatItCannotKeep(t *testing.T) {
	t.Parallel()
	load := func(t *testing.T, body string) (domainmail.VersionedServerDraft, error, *draftGraph) {
		t.Helper()
		p, accountID, graph := newDraftProvider(t, map[string]func(http.ResponseWriter, *http.Request){"GET " + draftPath: respond(http.StatusOK, body)})
		id := heldDraft(t, accountID, draftChangeKey).MessageID()
		draft, err := p.LoadServerDraft(context.Background(), accountID, id)
		return draft, err, graph
	}
	draft, err, graph := load(t, draftWithFilesJSON(fileJSON(fileKind, "f1", "a.txt", 5, false), fileJSON(fileKind, "f2", "b.txt", 7, false)))
	if err != nil {
		t.Fatalf("LoadServerDraft() error = %v", err)
	}
	if files := draft.Attachments(); len(files) != 2 || files[0].Name() != "a.txt" || files[1].Name() != "b.txt" {
		t.Fatalf("files = %d, want a.txt and b.txt", len(files))
	}
	reads := graph.seen(http.MethodGet, draftPath)
	if len(reads) != 1 || !strings.Contains(reads[0].rawQuery, "attachments") || strings.Contains(reads[0].rawQuery, "contentBytes") {
		t.Fatalf("read query = %q, want one that expands the attachment list without their bytes", reads[0].rawQuery)
	}
	for name, body := range map[string]string{
		"an inline file":                    draftWithFilesJSON(fileJSON(fileKind, "f1", "logo.png", 5, true)),
		"an attached message":               draftWithFilesJSON(fileJSON("#microsoft.graph.itemAttachment", "f1", "msg", 5, false)),
		"a reference link":                  draftWithFilesJSON(fileJSON("#microsoft.graph.referenceAttachment", "f1", "link", 5, false)),
		"a file without a length":           draftWithFilesJSON(map[string]any{"@odata.type": fileKind, "id": "f1", "name": "a.txt", "contentType": "text/plain", "isInline": false}),
		"files the list does not show":      draftJSON(map[string]any{"hasAttachments": true, "attachments": []any{}}),
		"a list that has a further page":    draftJSON(map[string]any{"hasAttachments": true, "attachments": []any{fileJSON(fileKind, "f1", "a.txt", 5, false)}, "attachments@odata.nextLink": "https://graph.example.test/next"}),
		"no attachment flag":                draftJSON(map[string]any{"hasAttachments": nil}),
		"a flag that says no with a list":   draftJSON(map[string]any{"hasAttachments": false, "attachments": nil}),
		"a file over the per-file bound":    draftWithFilesJSON(fileJSON(fileKind, "f1", "big.bin", int(domainmail.MaxOutgoingAttachmentBytes)+1, false)),
		"files over the total, one by one":  draftWithFilesJSON(fileJSON(fileKind, "f1", "a.bin", int(domainmail.MaxOutgoingAttachmentBytes), false), fileJSON(fileKind, "f2", "b.bin", 1, false)),
		"two files with one identifier":     draftWithFilesJSON(fileJSON(fileKind, "f1", "a.txt", 5, false), fileJSON(fileKind, "f1", "b.txt", 5, false)),
		"a file with an empty identifier":   draftWithFilesJSON(fileJSON(fileKind, "", "a.txt", 5, false)),
		"a file that is a zero-length file": draftWithFilesJSON(fileJSON(fileKind, "f1", "a.txt", 0, false)),
	} {
		if _, err, _ := load(t, body); !errors.Is(err, appmail.ErrDraftNotEditable) {
			t.Errorf("%s: error = %v, want ErrDraftNotEditable", name, err)
		}
	}
}

func TestProvider_CreateServerDraftUploadsEachFileOnceThenReadsTheDraft(t *testing.T) {
	t.Parallel()
	operationID := domainmail.NewDraftOperationID()
	content := draftContent(t, "Synthetic subject", "Synthetic body", "bob@example.test")
	created := draftJSON(map[string]any{
		"singleValueExtendedProperties": []any{map[string]any{"id": draftOpTag, "value": operationID.UUID().String()}},
	})
	p, accountID, graph := newDraftProvider(t, map[string]func(http.ResponseWriter, *http.Request){
		"POST /v1.0/me/messages":  respond(http.StatusCreated, created),
		"POST " + attachmentsPath: respond(http.StatusCreated, `{"id":"new"}`),
		"GET " + draftPath:        respond(http.StatusOK, draftWithFilesJSON(fileJSON(fileKind, "n1", "a.txt", 5, false), fileJSON(fileKind, "n2", "b.txt", 6, false))),
	})
	draft, err := p.CreateServerDraft(context.Background(), accountID, operationID, content,
		[]domainmail.OutgoingAttachment{outgoingFile(t, "a.txt", "12345"), outgoingFile(t, "b.txt", "123456")})
	if err != nil {
		t.Fatalf("CreateServerDraft() error = %v", err)
	}
	if files := draft.Attachments(); len(files) != 2 || files[0].Name() != "a.txt" {
		t.Fatalf("returned files = %d, want the two the final read showed", len(files))
	}
	if got := len(graph.seen(http.MethodPost, "/v1.0/me/messages")); got != 1 {
		t.Errorf("creates = %d, want 1", got)
	}
	uploads := graph.seen(http.MethodPost, attachmentsPath)
	if len(uploads) != 2 || !strings.Contains(uploads[0].body, `"a.txt"`) || !strings.Contains(uploads[1].body, `"b.txt"`) {
		t.Fatalf("uploads = %d, want one POST per file in order", len(uploads))
	}
	if got := len(graph.seen(http.MethodGet, draftPath)); got != 1 {
		t.Errorf("final reads = %d, want 1", got)
	}
}

func TestProvider_CreateServerDraftThatStopsAfterTheDraftExistsIsPartialAndNeverRetried(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		status        int
		wantUncertain bool
	}{
		"a server error is uncertain":  {http.StatusInternalServerError, true},
		"a size refusal is definite":   {http.StatusRequestEntityTooLarge, false},
		"an unexplained 403 is unsure": {http.StatusForbidden, true},
		"a rate limit is definite":     {http.StatusTooManyRequests, false},
		"a gateway timeout is unknown": {http.StatusGatewayTimeout, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			operationID := domainmail.NewDraftOperationID()
			content := draftContent(t, "Synthetic subject", "Synthetic body", "bob@example.test")
			created := draftJSON(map[string]any{
				"singleValueExtendedProperties": []any{map[string]any{"id": draftOpTag, "value": operationID.UUID().String()}},
			})
			p, accountID, graph := newDraftProvider(t, map[string]func(http.ResponseWriter, *http.Request){
				"POST /v1.0/me/messages":  respond(http.StatusCreated, created),
				"POST " + attachmentsPath: respond(tc.status, `{}`),
			})
			_, err := p.CreateServerDraft(context.Background(), accountID, operationID, content, []domainmail.OutgoingAttachment{outgoingFile(t, "a.txt", "12345")})
			var partial *appmail.PartialDraftSaveError
			if !errors.As(err, &partial) || partial.DraftID.Value() != "draft-1" || partial.Uncertain != tc.wantUncertain {
				t.Fatalf("error = %v, want a partial save of draft-1 with uncertain=%v", err, tc.wantUncertain)
			}
			if errors.Is(err, appmail.ErrDraftSaveOutcomeUnknown) != tc.wantUncertain {
				t.Errorf("the unknown-outcome match = %v, want %v", !tc.wantUncertain, tc.wantUncertain)
			}
			if got := len(graph.seen(http.MethodPost, attachmentsPath)); got != 1 {
				t.Errorf("upload requests = %d, want 1: a stopped step is never repeated", got)
			}
			if got := len(graph.seen(http.MethodPost, "/v1.0/me/messages")); got != 1 {
				t.Errorf("creates = %d, want 1", got)
			}
		})
	}
}

func TestProvider_UpdateServerDraftRemovesThenAddsFilesAndReadsTheResult(t *testing.T) {
	t.Parallel()
	source := draftWithFilesJSON(fileJSON(fileKind, "f1", "a.txt", 5, false), fileJSON(fileKind, "f2", "b.txt", 6, false))
	after := draftWithFilesJSON(fileJSON(fileKind, "f2", "b.txt", 6, false), fileJSON(fileKind, "n1", "c.txt", 7, false))
	reads := 0
	p, accountID, graph := newDraftProvider(t, map[string]func(http.ResponseWriter, *http.Request){
		"GET " + draftPath: func(w http.ResponseWriter, _ *http.Request) {
			reads++
			body := source
			if reads > 1 {
				body = after
			}
			_, _ = w.Write([]byte(body))
		},
		"DELETE " + attachmentsPath + "/f1": respond(http.StatusNoContent, ``),
		"POST " + attachmentsPath:           respond(http.StatusCreated, `{"id":"n1"}`),
	})
	held, err := heldDraft(t, accountID, draftChangeKey).WithAttachments([]domainmail.Attachment{
		testAttachment(t, "f1", "a.txt", 5), testAttachment(t, "f2", "b.txt", 6),
	})
	if err != nil {
		t.Fatal(err)
	}
	update, err := domainmail.NewDraftFilesUpdate(held, held.Content(), []domainmail.OutgoingAttachment{outgoingFile(t, "c.txt", "1234567")}, []domainmail.AttachmentID{held.Attachments()[0].ID()})
	if err != nil {
		t.Fatal(err)
	}
	draft, err := p.UpdateServerDraft(context.Background(), accountID, update)
	if err != nil {
		t.Fatalf("UpdateServerDraft() error = %v", err)
	}
	if files := draft.Attachments(); len(files) != 2 || files[1].Name() != "c.txt" {
		t.Fatalf("files = %d, want b.txt and c.txt", len(files))
	}
	if len(graph.seen(http.MethodPatch, draftPath)) != 0 {
		t.Error("an unchanged body was written again")
	}
	if len(graph.seen(http.MethodDelete, attachmentsPath+"/f1")) != 1 || len(graph.seen(http.MethodPost, attachmentsPath)) != 1 {
		t.Error("the removal and the addition must each be one request")
	}
}

func TestProvider_UpdateServerDraftStoppedAfterARemovalIsPartialAndNotRepeated(t *testing.T) {
	t.Parallel()
	source := draftWithFilesJSON(fileJSON(fileKind, "f1", "a.txt", 5, false))
	p, accountID, graph := newDraftProvider(t, map[string]func(http.ResponseWriter, *http.Request){
		"GET " + draftPath:                  respond(http.StatusOK, source),
		"DELETE " + attachmentsPath + "/f1": respond(http.StatusNoContent, ``),
		"POST " + attachmentsPath:           respond(http.StatusBadGateway, `{}`),
	})
	held, err := heldDraft(t, accountID, draftChangeKey).WithAttachments([]domainmail.Attachment{testAttachment(t, "f1", "a.txt", 5)})
	if err != nil {
		t.Fatal(err)
	}
	update, err := domainmail.NewDraftFilesUpdate(held, held.Content(), []domainmail.OutgoingAttachment{outgoingFile(t, "c.txt", "1234567")}, []domainmail.AttachmentID{held.Attachments()[0].ID()})
	if err != nil {
		t.Fatal(err)
	}
	_, err = p.UpdateServerDraft(context.Background(), accountID, update)
	var partial *appmail.PartialDraftSaveError
	if !errors.As(err, &partial) || !partial.Uncertain {
		t.Fatalf("error = %v, want an uncertain partial save", err)
	}
	if len(graph.seen(http.MethodDelete, attachmentsPath+"/f1")) != 1 || len(graph.seen(http.MethodPost, attachmentsPath)) != 1 {
		t.Error("a stopped save repeated a write")
	}
}

func TestProvider_UpdateServerDraftRefusesBeforeAnyFileWriteWhenTheDraftChanged(t *testing.T) {
	t.Parallel()
	p, accountID, graph := newDraftProvider(t, map[string]func(http.ResponseWriter, *http.Request){
		"GET " + draftPath: respond(http.StatusOK, draftWithFilesJSON(fileJSON(fileKind, "f1", "a.txt", 5, false))),
	})
	held, err := heldDraft(t, accountID, "older-change-key").WithAttachments([]domainmail.Attachment{testAttachment(t, "f1", "a.txt", 5)})
	if err != nil {
		t.Fatal(err)
	}
	update, err := domainmail.NewDraftFilesUpdate(held, held.Content(), []domainmail.OutgoingAttachment{outgoingFile(t, "c.txt", "1234567")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpdateServerDraft(context.Background(), accountID, update); !errors.Is(err, appmail.ErrDraftChanged) {
		t.Fatalf("error = %v, want ErrDraftChanged", err)
	}
	if len(graph.seen(http.MethodPost, attachmentsPath))+len(graph.seen(http.MethodDelete, attachmentsPath+"/f1")) != 0 {
		t.Error("a stale draft was written")
	}
}

func testAttachment(t *testing.T, id, name string, size int64) domainmail.Attachment {
	t.Helper()
	attachmentID, err := domainmail.NewAttachmentID(id)
	if err != nil {
		t.Fatal(err)
	}
	file, err := domainmail.NewAttachment(attachmentID, name, "text/plain", shared.Some(size), domainmail.AttachmentKindFile, false)
	if err != nil {
		t.Fatal(err)
	}
	return file
}
