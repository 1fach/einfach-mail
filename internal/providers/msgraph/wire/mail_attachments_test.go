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

func TestMessageSelectRequestsHasAttachments(t *testing.T) {
	t.Parallel()
	for _, field := range strings.Split(transport.MessageSelect, ",") {
		if field == "hasAttachments" {
			return
		}
	}
	t.Fatalf("MessageSelect = %q, want hasAttachments in the projection", transport.MessageSelect)
}

func TestWireMessageChange_HasAttachmentsIsAStrictBoolean(t *testing.T) {
	t.Parallel()

	folder := mail.NewFolderReference(mustAccountID(t, "acc-1"), mustFolderID(t, "inbox"))
	id := mustMessageID(t, "msg-1")
	known := func(value bool) shared.Option[bool] { return shared.Some(value) }
	unknown := shared.None[bool]()

	cases := []struct {
		name string
		json string
		// priorKnown is the cached flag before the patch.
		prior shared.Option[bool]
		want  shared.Option[bool]
	}{
		{"true", `"hasAttachments": true`, unknown, known(true)},
		{"false", `"hasAttachments": false`, known(true), known(false)},
		{"omitted keeps the cached value", `"subject": "s"`, known(true), known(true)},
		{"omitted stays unknown", `"subject": "s"`, unknown, unknown},
		{"null is unknown", `"hasAttachments": null`, known(true), unknown},
		{"string true is unknown, never true", `"hasAttachments": "true"`, known(false), unknown},
		{"number is unknown", `"hasAttachments": 1`, known(true), unknown},
		{"object is unknown", `"hasAttachments": {"value": true}`, known(true), unknown},
		{"array is unknown", `"hasAttachments": [true]`, known(true), unknown},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var wireChange wire.WireMessageChange
			if err := json.Unmarshal([]byte(`{"id": "msg-1", `+tc.json+`}`), &wireChange); err != nil {
				t.Fatalf("an invalid hasAttachments must not fail decoding: %v", err)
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
			).WithHasAttachments(tc.prior))
			message.ApplyPatch(patch)
			if got := message.Metadata().HasAttachments(); got != tc.want {
				t.Fatalf("flag = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestDecodeMessageDeltaPage_InvalidHasAttachmentsDoesNotAbortThePage(t *testing.T) {
	t.Parallel()

	srv, api := newWireTLSFixture(t, http.NewServeMux())
	page, err := api.DecodeMessageDeltaPage([]byte(`{
		"value": [
			{"id": "with", "subject": "s", "from": null, "sender": null, "receivedDateTime": "2030-01-07T10:00:00Z", "isRead": false, "hasAttachments": true},
			{"id": "without", "subject": "s", "from": null, "sender": null, "receivedDateTime": "2030-01-07T10:00:00Z", "isRead": false, "hasAttachments": false},
			{"id": "garbled", "subject": "s", "from": null, "sender": null, "receivedDateTime": "2030-01-07T10:00:00Z", "isRead": false, "hasAttachments": "yes"},
			{"id": "absent", "subject": "s", "from": null, "sender": null, "receivedDateTime": "2030-01-07T10:00:00Z", "isRead": false}
		],
		"@odata.deltaLink": "` + srv.URL + `/v1.0/me/mailFolders/inbox/messages/delta?$deltatoken=t"
	}`))
	if err != nil {
		t.Fatalf("DecodeMessageDeltaPage: %v", err)
	}
	want := map[string]shared.Option[bool]{
		"with":    shared.Some(true),
		"without": shared.Some(false),
		"garbled": shared.None[bool](),
		"absent":  shared.None[bool](),
	}
	folder := mail.NewFolderReference(mustAccountID(t, "acc-1"), mustFolderID(t, "inbox"))
	changes := page.Changes()
	if len(changes) != len(want) {
		t.Fatalf("len(changes) = %d, want %d", len(changes), len(want))
	}
	for _, change := range changes {
		patch, _ := change.Upsert()
		message, complete := patch.CompleteMessage(folder, change.ID())
		if !complete {
			t.Fatalf("%s: patch did not complete", change.ID().Value())
		}
		if got := message.Metadata().HasAttachments(); got != want[change.ID().Value()] {
			t.Errorf("%s: flag = %v, want %v", change.ID().Value(), got, want[change.ID().Value()])
		}
	}
}

func mustAccountID(t *testing.T, value string) shared.AccountID {
	t.Helper()
	id, err := shared.NewAccountID(value)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func mustFolderID(t *testing.T, value string) shared.FolderID {
	t.Helper()
	id, err := shared.NewFolderID(value)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func mustMessageID(t *testing.T, value string) shared.MessageID {
	t.Helper()
	id, err := shared.NewMessageID(value)
	if err != nil {
		t.Fatal(err)
	}
	return id
}
