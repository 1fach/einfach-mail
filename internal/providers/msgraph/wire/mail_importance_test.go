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

func TestMessageSelectRequestsImportance(t *testing.T) {
	t.Parallel()
	for _, field := range strings.Split(transport.MessageSelect, ",") {
		if field == "importance" {
			return
		}
	}
	t.Fatalf("MessageSelect = %q, want importance in the projection", transport.MessageSelect)
}

func TestWireMessageChange_ImportanceIsAStrictEnum(t *testing.T) {
	t.Parallel()

	folder := mail.NewFolderReference(mustAccountID(t, "acc-1"), mustFolderID(t, "inbox"))
	id := mustMessageID(t, "msg-1")
	level := func(value mail.Importance) shared.Option[mail.Importance] { return shared.Some(value) }
	unknown := shared.None[mail.Importance]()

	cases := []struct {
		name string
		json string
		// prior is the cached importance before the patch.
		prior shared.Option[mail.Importance]
		want  shared.Option[mail.Importance]
	}{
		{"high", `"importance": "high"`, unknown, level(mail.ImportanceHigh)},
		{"normal", `"importance": "normal"`, level(mail.ImportanceHigh), level(mail.ImportanceNormal)},
		{"low", `"importance": "low"`, level(mail.ImportanceHigh), level(mail.ImportanceLow)},
		{"capitalized", `"importance": "High"`, unknown, level(mail.ImportanceHigh)},
		{"upper case", `"importance": "HIGH"`, unknown, level(mail.ImportanceHigh)},
		{"mixed case", `"importance": "nOrMaL"`, unknown, level(mail.ImportanceNormal)},
		{"omitted keeps the cached value", `"subject": "s"`, level(mail.ImportanceHigh), level(mail.ImportanceHigh)},
		{"omitted stays unknown", `"subject": "s"`, unknown, unknown},
		{"null is unknown", `"importance": null`, level(mail.ImportanceHigh), unknown},
		{"empty string is unknown", `"importance": ""`, level(mail.ImportanceHigh), unknown},
		{"unlisted value is unknown, never high", `"importance": "urgent"`, level(mail.ImportanceHigh), unknown},
		{"padded value is unknown", `"importance": "high "`, level(mail.ImportanceHigh), unknown},
		{"number is unknown", `"importance": 2`, level(mail.ImportanceHigh), unknown},
		{"boolean is unknown", `"importance": true`, level(mail.ImportanceHigh), unknown},
		{"object is unknown", `"importance": {"value": "high"}`, level(mail.ImportanceHigh), unknown},
		{"array is unknown", `"importance": ["high"]`, level(mail.ImportanceHigh), unknown},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var wireChange wire.WireMessageChange
			if err := json.Unmarshal([]byte(`{"id": "msg-1", `+tc.json+`}`), &wireChange); err != nil {
				t.Fatalf("an invalid importance must not fail decoding: %v", err)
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
			).WithImportance(tc.prior))
			message.ApplyPatch(patch)
			if got := message.Metadata().Importance(); got != tc.want {
				t.Fatalf("importance = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestDecodeMessageDeltaPage_InvalidImportanceDoesNotAbortThePage(t *testing.T) {
	t.Parallel()

	srv, api := newWireTLSFixture(t, http.NewServeMux())
	page, err := api.DecodeMessageDeltaPage([]byte(`{
		"value": [
			{"id": "high", "subject": "s", "from": null, "sender": null, "receivedDateTime": "2030-01-07T10:00:00Z", "isRead": false, "importance": "high"},
			{"id": "normal", "subject": "s", "from": null, "sender": null, "receivedDateTime": "2030-01-07T10:00:00Z", "isRead": false, "importance": "Normal"},
			{"id": "garbled", "subject": "s", "from": null, "sender": null, "receivedDateTime": "2030-01-07T10:00:00Z", "isRead": false, "importance": "very high"},
			{"id": "absent", "subject": "s", "from": null, "sender": null, "receivedDateTime": "2030-01-07T10:00:00Z", "isRead": false}
		],
		"@odata.deltaLink": "` + srv.URL + `/v1.0/me/mailFolders/inbox/messages/delta?$deltatoken=t"
	}`))
	if err != nil {
		t.Fatalf("DecodeMessageDeltaPage: %v", err)
	}
	want := map[string]shared.Option[mail.Importance]{
		"high":    shared.Some(mail.ImportanceHigh),
		"normal":  shared.Some(mail.ImportanceNormal),
		"garbled": shared.None[mail.Importance](),
		"absent":  shared.None[mail.Importance](),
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
		if got := message.Metadata().Importance(); got != want[change.ID().Value()] {
			t.Errorf("%s: importance = %v, want %v", change.ID().Value(), got, want[change.ID().Value()])
		}
	}
}
