package wire_test

import (
	"encoding/json"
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
