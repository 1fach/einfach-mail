package wire_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"
	"time"

	"einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/msgraph/transport"
	"einfach-mail/internal/providers/msgraph/wire"
)

func TestWireMessageChange_SparseNullVsOmittedDistinction(t *testing.T) {
	t.Parallel()

	accID, _ := shared.NewAccountID("acc-1")
	folderID, _ := shared.NewFolderID("inbox")
	msgID, _ := shared.NewMessageID("msg-1")
	folderRef := mail.NewFolderReference(accID, folderID)

	fromBox, _ := mail.NewMailbox("alice@example.test", shared.Some("Alice"))
	senderBox, _ := mail.NewMailbox("bot@example.test", shared.None[string]())
	preview, _ := mail.PreviewFromUntrusted("Opening line")
	origTime := time.Date(2030, 1, 7, 10, 0, 0, 0, time.UTC)

	msg := mail.NewMessage(
		folderRef,
		msgID,
		mail.NewMessageMetadata(
			mail.NewMessageOrigin(shared.Some(fromBox), shared.Some(senderBox)),
			origTime,
			mail.ReadStateUnread,
		).
			WithSubject(shared.Some("Original subject")).
			WithFollowUpFlagStatus(shared.Some(mail.FollowUpFlagged)).
			WithPreview(shared.Some(preview)),
	)

	// Explicit null clears subject & flag & bodyPreview; omitted from/sender/receivedDateTime stay intact!
	var wireChange wire.WireMessageChange
	if err := json.Unmarshal([]byte(`{
		"id": "msg-1",
		"subject": null,
		"isRead": true,
		"flag": null,
		"bodyPreview": null
	}`), &wireChange); err != nil {
		t.Fatalf("Unmarshal sparse change: %v", err)
	}

	change, err := wireChange.ToDomain()
	if err != nil {
		t.Fatalf("ToDomain: %v", err)
	}
	patch, ok := change.Upsert()
	if !ok {
		t.Fatalf("expected upsert change")
	}
	msg.ApplyPatch(patch)

	meta := msg.Metadata()
	if meta.Subject().IsSome() {
		t.Fatalf("explicit JSON null must clear subject")
	}
	if meta.FollowUpFlagStatus().IsSome() {
		t.Fatalf("explicit JSON null must clear follow-up flag")
	}
	if meta.Preview().IsSome() {
		t.Fatalf("explicit JSON null must clear bodyPreview")
	}
	if meta.ReadState() != mail.ReadStateRead {
		t.Fatalf("isRead=true must update read state to Read")
	}
	if !meta.Origin().From().IsSome() || !meta.Origin().Sender().IsSome() {
		t.Fatalf("omitted from/sender must remain unchanged")
	}
	if !meta.ReceivedAt().Equal(origTime) {
		t.Fatalf("omitted receivedDateTime must remain unchanged")
	}

	// Explicit null on isRead or receivedDateTime leaves the sparse patch field unset:
	// cached metadata stays intact on ApplyPatch, while uncached incomplete records are skipped cleanly.
	for _, sparseNull := range []string{
		`{"id":"msg-1","isRead":null}`,
		`{"id":"msg-1","receivedDateTime":null}`,
	} {
		var nullWire wire.WireMessageChange
		if err := json.Unmarshal([]byte(sparseNull), &nullWire); err != nil {
			t.Fatalf("Unmarshal(%s): %v", sparseNull, err)
		}
		nullChange, err := nullWire.ToDomain()
		if err != nil {
			t.Fatalf("ToDomain(%s) err = %v, want nil", sparseNull, err)
		}
		nullPatch, ok := nullChange.Upsert()
		if !ok {
			t.Fatalf("ToDomain(%s) expected upsert change", sparseNull)
		}
		if _, complete := nullPatch.CompleteMessage(folderRef, msgID); complete {
			t.Fatalf("ToDomain(%s) produced CompleteMessage == true, want false", sparseNull)
		}
		preserved := msg
		preserved.ApplyPatch(nullPatch)
		if preserved.Metadata().ReadState() != msg.Metadata().ReadState() {
			t.Fatalf("ToDomain(%s) changed ReadState from %v to %v", sparseNull, msg.Metadata().ReadState(), preserved.Metadata().ReadState())
		}
		if !preserved.Metadata().ReceivedAt().Equal(msg.Metadata().ReceivedAt()) {
			t.Fatalf("ToDomain(%s) changed ReceivedAt from %v to %v", sparseNull, msg.Metadata().ReceivedAt(), preserved.Metadata().ReceivedAt())
		}
	}

	// Genuinely malformed values MUST fail with ErrInvalidRecord.
	for _, bad := range []string{
		`{"id":"msg-1","receivedDateTime":"not-a-timestamp"}`,
		`{"id":"msg-1","flag":{"flagStatus":"unknownStatus"}}`,
	} {
		var badWire wire.WireMessageChange
		if err := json.Unmarshal([]byte(bad), &badWire); err != nil {
			t.Fatalf("Unmarshal(%s): %v", bad, err)
		}
		if _, err := badWire.ToDomain(); !errors.Is(err, transport.ErrInvalidRecord) {
			t.Fatalf("ToDomain(%s) err = %v, want ErrInvalidRecord", bad, err)
		}
	}

	// @removed record maps to Removed change.
	var removedWire wire.WireMessageChange
	if err := json.Unmarshal([]byte(`{"id":"msg-1","@removed":{"reason":"deleted"}}`), &removedWire); err != nil {
		t.Fatalf("Unmarshal removed: %v", err)
	}
	rem, err := removedWire.ToDomain()
	if err != nil || !rem.IsRemoved() {
		t.Fatalf("expected removed delta change, got (%v, %v)", rem, err)
	}
}

func TestDecodeMessageDeltaPage_NullIsReadAndReceivedDateTimeDoNotAbortPage(t *testing.T) {
	t.Parallel()

	accID, _ := shared.NewAccountID("acc-1")
	folderID, _ := shared.NewFolderID("folder-1")
	folderRef := mail.NewFolderReference(accID, folderID)

	srv, api := newWireTLSFixture(t, http.NewServeMux())
	deltaLink := srv.URL + "/v1.0/me/mailFolders/folder-1/messages/delta?$deltatoken=tok-1"
	payload := []byte(`{
		"value": [
			{
				"id": "msg-null-isread",
				"subject": "Draft stub",
				"from": null,
				"sender": null,
				"receivedDateTime": "2030-01-07T10:00:00Z",
				"isRead": null
			},
			{
				"id": "msg-null-received",
				"subject": "Stub without timestamp",
				"from": {"emailAddress": {"address": "alice@example.test", "name": "Alice"}},
				"sender": null,
				"receivedDateTime": null,
				"isRead": true
			},
			{
				"id": "msg-complete",
				"subject": "Complete item",
				"from": {"emailAddress": {"address": "alice@example.test", "name": "Alice"}},
				"sender": null,
				"receivedDateTime": "2030-01-07T11:00:00Z",
				"isRead": false
			}
		],
		"@odata.deltaLink": "` + deltaLink + `"
	}`)

	page, err := api.DecodeMessageDeltaPage(payload)
	if err != nil {
		t.Fatalf("DecodeMessageDeltaPage: %v", err)
	}
	changes := page.Changes()
	if len(changes) != 3 {
		t.Fatalf("len(changes) = %d, want 3", len(changes))
	}

	completeCount := 0
	for i, ch := range changes {
		patch, ok := ch.Upsert()
		if !ok {
			t.Fatalf("change[%d] expected upsert", i)
		}
		_, complete := patch.CompleteMessage(folderRef, ch.ID())
		if i < 2 && complete {
			t.Fatalf("change[%d] (%s) expected CompleteMessage == false", i, ch.ID().Value())
		}
		if i == 2 && !complete {
			t.Fatalf("change[2] (%s) expected CompleteMessage == true", ch.ID().Value())
		}
		if complete {
			completeCount++
		}
	}
	if completeCount != 1 {
		t.Fatalf("completeCount = %d, want 1", completeCount)
	}
}

func TestAPI_MoveMessageImmutableIDVerification(t *testing.T) {
	t.Parallel()

	accID, _ := shared.NewAccountID("acc-1")
	destID, _ := shared.NewFolderID("archive")
	msgID, _ := shared.NewMessageID("immutable-msg-1")
	destRef := mail.NewFolderReference(accID, destID)

	t.Run("accepts move only when ImmutableId is preserved", func(t *testing.T) {
		t.Parallel()

		_, api := newWireTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Prefer") != `IdType="ImmutableId"` {
				t.Errorf("MoveMessage missing Prefer: IdType=\"ImmutableId\"")
			}
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"immutable-msg-1","parentFolderId":"archive"}`))
		}))

		got, err := api.MoveMessage(context.Background(), msgID, destRef, syntheticToken(t))
		if err != nil || got.Value() != "immutable-msg-1" {
			t.Fatalf("MoveMessage = (%v, %v), want immutable-msg-1", got, err)
		}
	})

	t.Run("rejects move when server mutates ID (missing ImmutableId confirmation)", func(t *testing.T) {
		t.Parallel()

		_, api := newWireTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"mutated-non-immutable-id","parentFolderId":"archive"}`))
		}))

		if _, err := api.MoveMessage(context.Background(), msgID, destRef, syntheticToken(t)); !errors.Is(err, transport.ErrMessageMoveOutcomeUnknown) {
			t.Fatalf("mutated ID move err = %v, want ErrMessageMoveOutcomeUnknown", err)
		}
	})
}

func TestAPI_MessageDeltaResetAndForwardSourceAndMarkFolderRead(t *testing.T) {
	t.Parallel()

	accID, _ := shared.NewAccountID("acc-1")
	folderID, _ := shared.NewFolderID("inbox")
	msgID, _ := shared.NewMessageID("msg-src-1")
	folderRef := mail.NewFolderReference(accID, folderID)

	t.Run("410 Gone reset validates Location against folder path", func(t *testing.T) {
		t.Parallel()

		_, api := newWireTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.RawQuery == "spoof=1" {
				w.Header().Set("Location", "https://evil.example/v1.0/me/mailFolders/inbox/messages/delta?$deltatoken=&$select="+transport.MessageSelect)
				w.WriteHeader(http.StatusGone)
				return
			}
			w.Header().Set("Location", "https://"+r.Host+"/v1.0/me/mailFolders/inbox/messages/delta?$deltatoken=&$select="+transport.MessageSelect)
			w.WriteHeader(http.StatusGone)
		}))

		tok := syntheticToken(t)
		res, err := api.MessageDeltaPage(context.Background(), folderRef, wire.InitialMessageDeltaRequest(), tok)
		if err != nil || !res.IsReset {
			t.Fatalf("MessageDeltaPage 410 = (%+v, %v), want reset", res, err)
		}

		// Spoofed 410 Location rejected.
		spoofReq := wire.ContinueMessageDeltaRequest(mail.NewDeltaLink(res.ResetLink.Value()[:len(res.ResetLink.Value())-len("$deltatoken=&$select="+transport.MessageSelect)] + "spoof=1"))
		if _, err := api.MessageDeltaPage(context.Background(), folderRef, spoofReq, tok); !errors.Is(err, transport.ErrUnsafeLink) {
			t.Fatalf("spoofed 410 Location err = %v, want ErrUnsafeLink", err)
		}
	})

	t.Run("ReadForwardSourceText requires Preference-Applied text confirmation", func(t *testing.T) {
		t.Parallel()

		_, api := newWireTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Prefer") != `IdType="ImmutableId", outlook.body-content-type="text"` {
				t.Errorf("unexpected forward source Prefer header: %q", r.Header.Get("Prefer"))
			}
			// Omit Preference-Applied header -> must be rejected.
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"id":"msg-src-1","body":{"contentType":"text","content":"hello"}}`))
		}))

		source := mail.NewReplySource(folderRef, msgID)
		if _, err := api.ReadForwardSourceText(context.Background(), source, syntheticToken(t)); !errors.Is(err, transport.ErrInvalidResponse) {
			t.Fatalf("missing Preference-Applied err = %v, want ErrInvalidResponse", err)
		}
	})

	t.Run("MarkFolderRead blocks on read-receipt risk and batches safe unread items", func(t *testing.T) {
		t.Parallel()

		_, apiRisk := newWireTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"value":[{"id":"u1","isReadReceiptRequested":true}]}`))
		}))
		if _, err := apiRisk.MarkFolderRead(context.Background(), folderRef, syntheticToken(t)); !errors.Is(err, transport.ErrReadReceiptRisk) {
			t.Fatalf("read receipt risk err = %v, want ErrReadReceiptRisk", err)
		}

		_, apiOK := newWireTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/v1.0/$batch" {
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"responses":[{"id":"1","status":200,"body":{"isRead":true}},{"id":"2","status":404,"body":{}}]}`))
				return
			}
			_, _ = w.Write([]byte(`{"value":[{"id":"u1","isReadReceiptRequested":false},{"id":"u2","isReadReceiptRequested":false}]}`))
		}))
		res, err := apiOK.MarkFolderRead(context.Background(), folderRef, syntheticToken(t))
		if err != nil {
			t.Fatalf("MarkFolderRead: %v", err)
		}
		if res.Counts.Total != 2 || res.Counts.Confirmed != 1 || res.Counts.Failed != 1 || res.Counts.Uncertain != 0 {
			t.Fatalf("unexpected MarkFolderRead counts: %+v", res.Counts)
		}
	})
}

func TestAPI_MailWritesAndSendAndReplyAndForward(t *testing.T) {
	t.Parallel()

	accID, _ := shared.NewAccountID("acc-1")
	folderID, _ := shared.NewFolderID("inbox")
	msgID, _ := shared.NewMessageID("msg-1")
	folderRef := mail.NewFolderReference(accID, folderID)
	recip, _ := mail.ParseRecipient("bob@example.test")
	subj, _ := mail.ParseSubject("Hello")
	draft := mail.NewDraft(recip, subj, "Plain body")
	replyDraft := mail.NewReplyDraft(mail.NewReplySource(folderRef, msgID), "Reply body")
	replyAllDraft := mail.NewReplyAllDraft(mail.NewReplySource(folderRef, msgID), replyAllRecipients(t, []string{"bob@example.test"}, nil), mail.NewPlainTextBody("Reply all"))

	_, api := newWireTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPatch && r.URL.Path == "/v1.0/me/messages/msg-1":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if _, ok := body["isRead"]; ok {
				_, _ = w.Write([]byte(`{"isRead":true}`))
				return
			}
			_, _ = w.Write([]byte(`{"flag":{"flagStatus":"flagged"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v1.0/me/sendMail":
			w.WriteHeader(http.StatusAccepted)
		case r.Method == http.MethodPost && r.URL.Path == "/v1.0/me/messages/msg-1/reply":
			w.WriteHeader(http.StatusAccepted)
		case r.Method == http.MethodPost && r.URL.Path == "/v1.0/me/messages/msg-1/createReplyAll":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"draft-ra-1"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v1.0/me/messages/draft-ra-1/send":
			w.WriteHeader(http.StatusAccepted)
		case r.Method == http.MethodPost && r.URL.Path == "/v1.0/me/messages/msg-1/copy":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"copied-2","parentFolderId":"inbox"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))

	tok := syntheticToken(t)
	if st, err := api.SetMessageReadState(context.Background(), msgID, mail.ReadStateRead, tok); err != nil || st != mail.ReadStateRead {
		t.Fatalf("SetMessageReadState = (%v, %v)", st, err)
	}
	if fl, err := api.SetMessageFollowUpFlagStatus(context.Background(), msgID, mail.FollowUpFlagged, tok); err != nil || fl != mail.FollowUpFlagged {
		t.Fatalf("SetMessageFollowUpFlagStatus = (%v, %v)", fl, err)
	}
	if copied, err := api.CopyMessage(context.Background(), msgID, folderRef, tok); err != nil || copied.Value() != "copied-2" {
		t.Fatalf("CopyMessage = (%v, %v)", copied, err)
	}
	if err := api.SendMail(context.Background(), draft, tok); err != nil {
		t.Fatalf("SendMail: %v", err)
	}
	if err := api.ReplyToMessage(context.Background(), replyDraft, tok); err != nil {
		t.Fatalf("ReplyToMessage: %v", err)
	}
	draftID, err := api.CreateReplyAllDraft(context.Background(), replyAllDraft, tok)
	if err != nil || draftID.Value() != "draft-ra-1" {
		t.Fatalf("CreateReplyAllDraft = (%v, %v)", draftID, err)
	}
	if err := api.SendDraft(context.Background(), draftID, tok); err != nil {
		t.Fatalf("SendDraft: %v", err)
	}
}
