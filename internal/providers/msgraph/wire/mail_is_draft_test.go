package wire_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/msgraph/transport"
	"einfach-mail/internal/providers/msgraph/wire"
)

func TestMessageSelectRequestsIsDraft(t *testing.T) {
	t.Parallel()
	if !strings.Contains(","+transport.MessageSelect+",", ",isDraft,") {
		t.Fatalf("MessageSelect = %q, want isDraft in the projection", transport.MessageSelect)
	}
}

func TestWireMessageChange_IsDraftIsAStrictBoolean(t *testing.T) {
	t.Parallel()
	folder := mail.NewFolderReference(mustAccountID(t, "acc-1"), mustFolderID(t, "drafts"))
	id := mustMessageID(t, "msg-1")
	known := func(value bool) shared.Option[bool] { return shared.Some(value) }
	unknown := shared.None[bool]()

	for _, tc := range []struct {
		name  string
		json  string
		prior shared.Option[bool]
		want  shared.Option[bool]
	}{
		{"true", `"isDraft": true`, unknown, known(true)},
		{"false", `"isDraft": false`, known(true), known(false)},
		{"omitted keeps the cached value", `"subject": "s"`, known(true), known(true)},
		{"omitted stays unknown", `"subject": "s"`, unknown, unknown},
		{"null is unknown", `"isDraft": null`, known(true), unknown},
		{"string true is unknown, never true", `"isDraft": "true"`, known(false), unknown},
		{"number is unknown", `"isDraft": 1`, known(false), unknown},
		{"object is unknown", `"isDraft": {"value": true}`, known(false), unknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var wireChange wire.WireMessageChange
			if err := json.Unmarshal([]byte(`{"id": "msg-1", `+tc.json+`}`), &wireChange); err != nil {
				t.Fatalf("an invalid isDraft must not fail decoding: %v", err)
			}
			change, err := wireChange.ToDomain()
			if err != nil {
				t.Fatalf("ToDomain: %v", err)
			}
			patch, ok := change.Upsert()
			if !ok {
				t.Fatal("expected an upsert change")
			}
			message := mail.NewMessage(folder, id, mail.NewMessageMetadata(
				mail.NewMessageOrigin(shared.None[mail.Mailbox](), shared.None[mail.Mailbox]()),
				time.Unix(0, 0), mail.ReadStateRead,
			).WithIsDraft(tc.prior))
			message.ApplyPatch(patch)
			if got := message.Metadata().IsDraft(); got != tc.want {
				t.Fatalf("flag = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestDecodeMessageDeltaPage_UnsentDraftWithoutFromOrSenderIsComplete(t *testing.T) {
	t.Parallel()
	folder := mail.NewFolderReference(mustAccountID(t, "acc-1"), mustFolderID(t, "drafts"))
	srv, api := newWireTLSFixture(t, http.NewServeMux())
	payload := []byte(`{
		"value": [
			{"id":"draft-1","subject":"Synthetic draft","receivedDateTime":"2030-01-07T10:00:00Z","isRead":true,"isDraft":true},
			{"id":"draft-2","receivedDateTime":"2030-01-07T10:00:00Z","isRead":true,"isDraft":true}
		],
		"@odata.deltaLink": "` + srv.URL + `/v1.0/me/mailFolders/drafts/messages/delta?$deltatoken=tok-1"
	}`)

	page, err := api.DecodeMessageDeltaPage(payload)
	if err != nil {
		t.Fatalf("DecodeMessageDeltaPage: %v", err)
	}
	changes := page.Changes()
	if len(changes) != 2 {
		t.Fatalf("len(changes) = %d, want 2", len(changes))
	}
	for i, wantSubject := range []shared.Option[string]{shared.Some("Synthetic draft"), shared.None[string]()} {
		patch, ok := changes[i].Upsert()
		if !ok {
			t.Fatalf("change[%d] is not an upsert", i)
		}
		message, complete := patch.CompleteMessage(folder, changes[i].ID())
		if !complete {
			t.Fatalf("change[%d] draft without from and sender is not complete", i)
		}
		metadata := message.Metadata()
		if metadata.Subject() != wantSubject {
			t.Errorf("change[%d] subject = %v, want %v", i, metadata.Subject(), wantSubject)
		}
		if metadata.Origin().From().IsSome() || metadata.Origin().Sender().IsSome() {
			t.Errorf("change[%d] omitted from and sender must be None", i)
		}
		if metadata.IsDraft() != shared.Some(true) {
			t.Errorf("change[%d] IsDraft = %v, want Some(true)", i, metadata.IsDraft())
		}
	}
}

func TestDecodeMessageDeltaPage_UpdateOmittingFromAndSenderKeepsTheCachedOnes(t *testing.T) {
	t.Parallel()
	folder := mail.NewFolderReference(mustAccountID(t, "acc-1"), mustFolderID(t, "drafts"))
	srv, api := newWireTLSFixture(t, http.NewServeMux())
	payload := []byte(`{
		"value": [{"id":"draft-1","subject":"Edited draft","isDraft":true}],
		"@odata.deltaLink": "` + srv.URL + `/v1.0/me/mailFolders/drafts/messages/delta?$deltatoken=tok-1"
	}`)
	page, err := api.DecodeMessageDeltaPage(payload)
	if err != nil {
		t.Fatalf("DecodeMessageDeltaPage: %v", err)
	}
	patch, ok := page.Changes()[0].Upsert()
	if !ok {
		t.Fatal("expected an upsert change")
	}
	from, err := mail.NewMailbox("from@example.test", shared.None[string]())
	if err != nil {
		t.Fatal(err)
	}
	sender, err := mail.NewMailbox("sender@example.test", shared.None[string]())
	if err != nil {
		t.Fatal(err)
	}
	message := mail.NewMessage(folder, mustMessageID(t, "draft-1"), mail.NewMessageMetadata(
		mail.NewMessageOrigin(shared.Some(from), shared.Some(sender)),
		time.Unix(0, 0), mail.ReadStateRead,
	).WithSubject(shared.Some("Old subject")))
	message.ApplyPatch(patch)
	metadata := message.Metadata()
	if subject, _ := metadata.Subject().Get(); subject != "Edited draft" {
		t.Errorf("subject = %q, want the update", subject)
	}
	if got, _ := metadata.Origin().From().Get(); got != from {
		t.Error("omitted from did not keep the cached value")
	}
	if got, _ := metadata.Origin().Sender().Get(); got != sender {
		t.Error("omitted sender did not keep the cached value")
	}
}

func TestDecodeMessageSearchPage_KeepsAnUnsentDraftWithoutFromOrSender(t *testing.T) {
	t.Parallel()
	folder := mail.NewFolderReference(mustAccountID(t, "acc-1"), mustFolderID(t, "drafts"))
	_, api := newWireTLSFixture(t, http.NewServeMux())
	page, err := api.DecodeMessageSearchPage(folder, []byte(
		`{"value":[{"id":"draft-1","subject":"Synthetic draft","receivedDateTime":"2030-01-07T10:00:00Z","isRead":true,"isDraft":true}]}`))
	if err != nil {
		t.Fatalf("DecodeMessageSearchPage: %v", err)
	}
	if len(page.Hits) != 1 {
		t.Fatalf("hits = %d, want the unsent draft", len(page.Hits))
	}
	metadata := page.Hits[0].Metadata()
	if metadata.Origin().From().IsSome() || metadata.Origin().Sender().IsSome() || metadata.IsDraft() != shared.Some(true) {
		t.Errorf("hit = %+v, want a draft without from and sender", metadata)
	}
}
