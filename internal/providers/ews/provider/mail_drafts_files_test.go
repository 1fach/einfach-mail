package provider_test

import (
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"testing"

	appmail "einfach-mail/internal/application/mail"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

func ewsFileXML(id, name string, size int) string {
	return `<t:FileAttachment><t:AttachmentId Id="` + id + `"/><t:Name>` + name + `</t:Name><t:ContentType>text/plain</t:ContentType><t:Size>` +
		strings.TrimSpace(strings.Repeat(" ", 0)) + itoa(size) + `</t:Size><t:IsInline>false</t:IsInline></t:FileAttachment>`
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var digits []byte
	for ; n > 0; n /= 10 {
		digits = append([]byte{byte('0' + n%10)}, digits...)
	}
	return string(digits)
}

func withFiles(files ...string) map[string]string {
	return map[string]string{
		"attachments": `<t:HasAttachments>` + map[bool]string{true: "true", false: "false"}[len(files) > 0] + `</t:HasAttachments><t:Attachments>` + strings.Join(files, "") + `</t:Attachments>`,
	}
}

func ewsOutgoing(t *testing.T, name, data string) domainmail.OutgoingAttachment {
	t.Helper()
	file, err := domainmail.NewOutgoingAttachment(name, "text/plain", []byte(data))
	if err != nil {
		t.Fatal(err)
	}
	return file
}

func ewsHeldWithFiles(t *testing.T, accountID domainshared.AccountID, files ...domainmail.Attachment) domainmail.VersionedServerDraft {
	t.Helper()
	draft, err := heldDraft(t, accountID, "ck-1").WithAttachments(files)
	if err != nil {
		t.Fatal(err)
	}
	return draft
}

func ewsServerFile(t *testing.T, id, name string, size int64) domainmail.Attachment {
	t.Helper()
	attachmentID, err := domainmail.NewAttachmentID(id)
	if err != nil {
		t.Fatal(err)
	}
	file, err := domainmail.NewAttachment(attachmentID, name, "text/plain", domainshared.Some(size), domainmail.AttachmentKindFile, false)
	if err != nil {
		t.Fatal(err)
	}
	return file
}

func TestLoadServerDraftShowsFilesAndRefusesWhatItCannotKeep(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		overrides map[string]string
		wantNames []string
		wantErr   error
	}{
		"two files":           {withFiles(ewsFileXML("a1", "a.txt", 5), ewsFileXML("a2", "b.txt", 6)), []string{"a.txt", "b.txt"}, nil},
		"no files":            {withFiles(), nil, nil},
		"an attached item":    {map[string]string{"attachments": `<t:HasAttachments>true</t:HasAttachments><t:Attachments><t:ItemAttachment><t:AttachmentId Id="i1"/><t:Name>msg</t:Name><t:Size>5</t:Size><t:IsInline>false</t:IsInline></t:ItemAttachment></t:Attachments>`}, nil, appmail.ErrDraftNotEditable},
		"a reference":         {map[string]string{"attachments": `<t:HasAttachments>true</t:HasAttachments><t:Attachments><t:ReferenceAttachment><t:AttachmentId Id="r1"/><t:Name>link</t:Name><t:Size>5</t:Size><t:IsInline>false</t:IsInline></t:ReferenceAttachment></t:Attachments>`}, nil, appmail.ErrDraftNotEditable},
		"an inline file":      {map[string]string{"attachments": `<t:HasAttachments>true</t:HasAttachments><t:Attachments><t:FileAttachment><t:AttachmentId Id="l1"/><t:Name>logo.png</t:Name><t:Size>5</t:Size><t:IsInline>true</t:IsInline></t:FileAttachment></t:Attachments>`}, nil, appmail.ErrDraftNotEditable},
		"a contact photo":     {map[string]string{"attachments": `<t:HasAttachments>true</t:HasAttachments><t:Attachments><t:FileAttachment><t:AttachmentId Id="p1"/><t:Name>photo.jpg</t:Name><t:Size>5</t:Size><t:IsContactPhoto>true</t:IsContactPhoto></t:FileAttachment></t:Attachments>`}, nil, appmail.ErrDraftNotEditable},
		"a file with no size": {map[string]string{"attachments": `<t:HasAttachments>true</t:HasAttachments><t:Attachments><t:FileAttachment><t:AttachmentId Id="a1"/><t:Name>a.txt</t:Name></t:FileAttachment></t:Attachments>`}, nil, appmail.ErrDraftNotEditable},
		"files not listed":    {map[string]string{"attachments": `<t:HasAttachments>true</t:HasAttachments>`}, nil, appmail.ErrDraftNotEditable},
		"flag missing":        {map[string]string{"attachments": ``}, nil, appmail.ErrDraftNotEditable},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var srv *syntheticEWS
			prov, accountID, server, s := newDraftProvider(t, map[string]func(string) (int, string){
				"GetItem": func(string) (int, string) {
					return http.StatusOK, srv.envelope(itemMessage("GetItem", draftItemXML(tc.overrides)))
				},
			})
			srv = s
			id, _ := domainshared.NewMessageID("draft-1")
			draft, err := prov.LoadServerDraft(t.Context(), accountID, id)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("error = %v, want %v", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("LoadServerDraft() error = %v", err)
			}
			var got []string
			for _, file := range draft.Attachments() {
				got = append(got, file.Name())
			}
			if strings.Join(got, ",") != strings.Join(tc.wantNames, ",") {
				t.Fatalf("files = %v, want %v", got, tc.wantNames)
			}
			if !strings.Contains(server.last("GetItem"), `item:Attachments`) {
				t.Errorf("GetItem does not ask for the attachment list:\n%s", server.last("GetItem"))
			}
		})
	}
}

func TestCreateServerDraftWithFilesWritesThemInTheMIMEInOneRequest(t *testing.T) {
	t.Parallel()
	var srv *syntheticEWS
	prov, accountID, server, s := newDraftProvider(t, map[string]func(string) (int, string){
		"CreateItem": func(string) (int, string) {
			return http.StatusOK, srv.envelope(itemMessage("CreateItem", `<t:Message><t:ItemId Id="draft-1" ChangeKey="ck-1"/></t:Message>`))
		},
		"GetItem": func(string) (int, string) {
			return http.StatusOK, srv.envelope(itemMessage("GetItem", draftItemXML(withFiles(ewsFileXML("a1", "a.txt", 5)))))
		},
	})
	srv = s
	content := draftContent(t, "Synthetic subject", "Synthetic body", []string{"bob@example.test"})
	draft, err := prov.CreateServerDraft(t.Context(), accountID, domainmail.NewDraftOperationID(), content, []domainmail.OutgoingAttachment{ewsOutgoing(t, "a.txt", "12345")})
	if err != nil {
		t.Fatalf("CreateServerDraft() error = %v", err)
	}
	if files := draft.Attachments(); len(files) != 1 || files[0].Name() != "a.txt" {
		t.Fatalf("draft files = %d, want the one the read showed", len(files))
	}
	if server.count("CreateItem") != 1 || server.count("CreateAttachment") != 0 {
		t.Fatalf("writes = %d CreateItem, %d CreateAttachment, want the files inside the one create", server.count("CreateItem"), server.count("CreateAttachment"))
	}
	mime, err := base64.StdEncoding.DecodeString(extractXMLText(server.last("CreateItem"), "MimeContent"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(mime), `filename=a.txt`) || !strings.Contains(strings.ToLower(string(mime)), "multipart/mixed") {
		t.Errorf("the MIME does not carry the file as a mixed part:\n%s", mime)
	}
}

func TestCreateServerDraftWithFilesThatCannotBeReadBackNamesTheDraft(t *testing.T) {
	t.Parallel()
	var srv *syntheticEWS
	prov, accountID, server, s := newDraftProvider(t, map[string]func(string) (int, string){
		"CreateItem": func(string) (int, string) {
			return http.StatusOK, srv.envelope(itemMessage("CreateItem", `<t:Message><t:ItemId Id="draft-1" ChangeKey="ck-1"/></t:Message>`))
		},
		"GetItem": func(string) (int, string) { return http.StatusInternalServerError, "" },
	})
	srv = s
	content := draftContent(t, "Synthetic subject", "Synthetic body", []string{"bob@example.test"})
	_, err := prov.CreateServerDraft(t.Context(), accountID, domainmail.NewDraftOperationID(), content, []domainmail.OutgoingAttachment{ewsOutgoing(t, "a.txt", "12345")})
	var partial *appmail.PartialDraftSaveError
	if !errors.As(err, &partial) || partial.DraftID.Value() != "draft-1" || !partial.Uncertain {
		t.Fatalf("error = %v, want an uncertain partial save of draft-1", err)
	}
	if server.count("CreateItem") != 1 {
		t.Errorf("creates = %d, want 1: the create is never repeated", server.count("CreateItem"))
	}
}

func TestUpdateServerDraftRemovesThenAddsFilesAndReadsTheResult(t *testing.T) {
	t.Parallel()
	var srv *syntheticEWS
	prov, accountID, server, s := newDraftProvider(t, map[string]func(string) (int, string){
		"GetItem": func(string) (int, string) {
			return http.StatusOK, srv.envelope(itemMessage("GetItem", draftItemXML(withFiles(ewsFileXML("a1", "a.txt", 5), ewsFileXML("n1", "c.txt", 7)))))
		},
		"DeleteAttachment": func(string) (int, string) {
			return http.StatusOK, srv.envelope(`<m:DeleteAttachmentResponse><m:ResponseMessages><m:DeleteAttachmentResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:RootItemId RootItemId="draft-1" RootItemChangeKey="ck-2"/></m:DeleteAttachmentResponseMessage></m:ResponseMessages></m:DeleteAttachmentResponse>`)
		},
		"CreateAttachment": func(string) (int, string) {
			return http.StatusOK, srv.envelope(`<m:CreateAttachmentResponse><m:ResponseMessages><m:CreateAttachmentResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Attachments><t:FileAttachment><t:AttachmentId Id="n1" RootItemId="draft-1" RootItemChangeKey="ck-3"/></t:FileAttachment></m:Attachments></m:CreateAttachmentResponseMessage></m:ResponseMessages></m:CreateAttachmentResponse>`)
		},
	})
	srv = s
	held := ewsHeldWithFiles(t, accountID, ewsServerFile(t, "a0", "b.txt", 6), ewsServerFile(t, "a1", "a.txt", 5))
	update, err := domainmail.NewDraftFilesUpdate(held, held.Content(), []domainmail.OutgoingAttachment{ewsOutgoing(t, "c.txt", "1234567")}, []domainmail.AttachmentID{held.Attachments()[0].ID()})
	if err != nil {
		t.Fatal(err)
	}
	draft, err := prov.UpdateServerDraft(t.Context(), accountID, update)
	if err != nil {
		t.Fatalf("UpdateServerDraft() error = %v", err)
	}
	if files := draft.Attachments(); len(files) != 2 || files[1].Name() != "c.txt" {
		t.Fatalf("files = %d, want the two the final read showed", len(files))
	}
	if server.count("UpdateItem") != 0 {
		t.Error("an unchanged body was written again")
	}
	if !strings.Contains(server.last("DeleteAttachment"), `Id="a0"`) {
		t.Errorf("DeleteAttachment does not name the removed file:\n%s", server.last("DeleteAttachment"))
	}
	if !strings.Contains(server.last("CreateAttachment"), `ChangeKey="ck-2"`) {
		t.Errorf("CreateAttachment does not use the change key the removal returned:\n%s", server.last("CreateAttachment"))
	}
}

func TestUpdateServerDraftStoppedAfterARemovalIsPartialAndNotRepeated(t *testing.T) {
	t.Parallel()
	var srv *syntheticEWS
	prov, accountID, server, s := newDraftProvider(t, map[string]func(string) (int, string){
		"GetItem": func(string) (int, string) {
			return http.StatusOK, srv.envelope(itemMessage("GetItem", draftItemXML(withFiles(ewsFileXML("a1", "a.txt", 5)))))
		},
		"DeleteAttachment": func(string) (int, string) {
			return http.StatusOK, srv.envelope(`<m:DeleteAttachmentResponse><m:ResponseMessages><m:DeleteAttachmentResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:RootItemId RootItemId="draft-1" RootItemChangeKey="ck-2"/></m:DeleteAttachmentResponseMessage></m:ResponseMessages></m:DeleteAttachmentResponse>`)
		},
		"CreateAttachment": func(string) (int, string) { return http.StatusInternalServerError, "" },
	})
	srv = s
	held := ewsHeldWithFiles(t, accountID, ewsServerFile(t, "a1", "a.txt", 5))
	update, err := domainmail.NewDraftFilesUpdate(held, held.Content(), []domainmail.OutgoingAttachment{ewsOutgoing(t, "c.txt", "1234567")}, []domainmail.AttachmentID{held.Attachments()[0].ID()})
	if err != nil {
		t.Fatal(err)
	}
	_, err = prov.UpdateServerDraft(t.Context(), accountID, update)
	var partial *appmail.PartialDraftSaveError
	if !errors.As(err, &partial) || partial.DraftID.Value() != "draft-1" || !partial.Uncertain {
		t.Fatalf("error = %v, want an uncertain partial save of draft-1", err)
	}
	if server.count("DeleteAttachment") != 1 || server.count("CreateAttachment") != 1 {
		t.Errorf("writes = %d deletes, %d creates, want one each", server.count("DeleteAttachment"), server.count("CreateAttachment"))
	}
}

func TestUpdateServerDraftFirstFileWriteRefusedIsAPlainError(t *testing.T) {
	t.Parallel()
	var srv *syntheticEWS
	prov, accountID, _, s := newDraftProvider(t, map[string]func(string) (int, string){
		"GetItem": func(string) (int, string) {
			return http.StatusOK, srv.envelope(itemMessage("GetItem", draftItemXML(withFiles(ewsFileXML("a1", "a.txt", 5)))))
		},
		"DeleteAttachment": func(string) (int, string) {
			return http.StatusOK, srv.envelope(errorMessage("DeleteAttachment", "ErrorAccessDenied"))
		},
	})
	srv = s
	held := ewsHeldWithFiles(t, accountID, ewsServerFile(t, "a1", "a.txt", 5))
	update, err := domainmail.NewDraftFilesUpdate(held, held.Content(), nil, []domainmail.AttachmentID{held.Attachments()[0].ID()})
	if err != nil {
		t.Fatal(err)
	}
	_, err = prov.UpdateServerDraft(t.Context(), accountID, update)
	var partial *appmail.PartialDraftSaveError
	if err == nil || errors.As(err, &partial) || errors.Is(err, appmail.ErrDraftSaveOutcomeUnknown) {
		t.Fatalf("error = %v, want a definite plain refusal: nothing of this save is on the server", err)
	}
}
