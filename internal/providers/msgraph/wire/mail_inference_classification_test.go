package wire_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"einfach-mail/internal/domain/account"
	"einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/msgraph/transport"
	"einfach-mail/internal/providers/msgraph/wire"
)

type classificationOption = shared.Option[mail.InferenceClassification]

func TestMessageSelectRequestsInferenceClassification(t *testing.T) {
	t.Parallel()
	for _, field := range strings.Split(transport.MessageSelect, ",") {
		if field == "inferenceClassification" {
			return
		}
	}
	t.Fatalf("MessageSelect = %q, want inferenceClassification in the projection", transport.MessageSelect)
}

func TestGraphAdvertisesSettingInferenceClassification(t *testing.T) {
	t.Parallel()
	if !wire.GraphAccountCapabilities().Mail().Supports(account.MailActionSetInferenceClassification) {
		t.Fatal("a Graph account must support Focused and Other changes")
	}
	found := false
	for _, action := range wire.GraphMailActions() {
		found = found || action == account.MailActionSetInferenceClassification
	}
	if !found {
		t.Fatal("GraphMailActions omits SetInferenceClassification")
	}
}

func TestWireMessageChange_InferenceClassificationIsAStrictEnum(t *testing.T) {
	t.Parallel()

	folder := mail.NewFolderReference(mustAccountID(t, "acc-1"), mustFolderID(t, "inbox"))
	id := mustMessageID(t, "msg-1")
	value := func(c mail.InferenceClassification) classificationOption { return shared.Some(c) }
	unknown := shared.None[mail.InferenceClassification]()

	cases := []struct {
		name  string
		json  string
		prior classificationOption
		want  classificationOption
	}{
		{"focused", `"inferenceClassification": "focused"`, unknown, value(mail.InferenceClassificationFocused)},
		{"other", `"inferenceClassification": "other"`, value(mail.InferenceClassificationFocused), value(mail.InferenceClassificationOther)},
		{"capitalized", `"inferenceClassification": "Other"`, unknown, value(mail.InferenceClassificationOther)},
		{"upper case", `"inferenceClassification": "FOCUSED"`, unknown, value(mail.InferenceClassificationFocused)},
		{"omitted keeps the cached value", `"subject": "s"`, value(mail.InferenceClassificationOther), value(mail.InferenceClassificationOther)},
		{"omitted stays unknown", `"subject": "s"`, unknown, unknown},
		{"null is unknown", `"inferenceClassification": null`, value(mail.InferenceClassificationOther), unknown},
		{"empty string is unknown", `"inferenceClassification": ""`, value(mail.InferenceClassificationOther), unknown},
		{"unlisted value is unknown, never focused", `"inferenceClassification": "primary"`, value(mail.InferenceClassificationFocused), unknown},
		{"padded value is unknown", `"inferenceClassification": "other "`, value(mail.InferenceClassificationOther), unknown},
		{"number is unknown", `"inferenceClassification": 1`, value(mail.InferenceClassificationFocused), unknown},
		{"boolean is unknown", `"inferenceClassification": true`, value(mail.InferenceClassificationFocused), unknown},
		{"object is unknown", `"inferenceClassification": {"value": "other"}`, value(mail.InferenceClassificationFocused), unknown},
		{"array is unknown", `"inferenceClassification": ["other"]`, value(mail.InferenceClassificationFocused), unknown},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var wireChange wire.WireMessageChange
			if err := json.Unmarshal([]byte(`{"id": "msg-1", `+tc.json+`}`), &wireChange); err != nil {
				t.Fatalf("an invalid classification must not fail decoding: %v", err)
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
			).WithInferenceClassification(tc.prior))
			message.ApplyPatch(patch)
			if got := message.Metadata().InferenceClassification(); got != tc.want {
				t.Fatalf("classification = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestDecodeMessageDeltaPage_InvalidInferenceClassificationDoesNotAbortThePage(t *testing.T) {
	t.Parallel()

	srv, api := newWireTLSFixture(t, http.NewServeMux())
	page, err := api.DecodeMessageDeltaPage([]byte(`{
		"value": [
			{"id": "focused", "subject": "s", "from": null, "sender": null, "receivedDateTime": "2030-01-07T10:00:00Z", "isRead": false, "inferenceClassification": "focused"},
			{"id": "other", "subject": "s", "from": null, "sender": null, "receivedDateTime": "2030-01-07T10:00:00Z", "isRead": false, "inferenceClassification": "Other"},
			{"id": "garbled", "subject": "s", "from": null, "sender": null, "receivedDateTime": "2030-01-07T10:00:00Z", "isRead": false, "inferenceClassification": "primary"},
			{"id": "absent", "subject": "s", "from": null, "sender": null, "receivedDateTime": "2030-01-07T10:00:00Z", "isRead": false}
		],
		"@odata.deltaLink": "` + srv.URL + `/v1.0/me/mailFolders/inbox/messages/delta?$deltatoken=t"
	}`))
	if err != nil {
		t.Fatalf("DecodeMessageDeltaPage: %v", err)
	}
	want := map[string]classificationOption{
		"focused": shared.Some(mail.InferenceClassificationFocused),
		"other":   shared.Some(mail.InferenceClassificationOther),
		"garbled": shared.None[mail.InferenceClassification](),
		"absent":  shared.None[mail.InferenceClassification](),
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
		if got := message.Metadata().InferenceClassification(); got != want[change.ID().Value()] {
			t.Errorf("%s: classification = %v, want %v", change.ID().Value(), got, want[change.ID().Value()])
		}
	}
}

func TestInferenceClassificationPatchBody(t *testing.T) {
	t.Parallel()
	for classification, want := range map[mail.InferenceClassification]string{
		mail.InferenceClassificationFocused: `{"inferenceClassification":"focused"}`,
		mail.InferenceClassificationOther:   `{"inferenceClassification":"other"}`,
	} {
		got, err := wire.InferenceClassificationPatchBody(classification)
		if err != nil || string(got) != want {
			t.Errorf("InferenceClassificationPatchBody(%v) = %q, %v; want %q", classification, got, err, want)
		}
	}
	for _, bad := range []mail.InferenceClassification{0, 3} {
		if _, err := wire.InferenceClassificationPatchBody(bad); !errors.Is(err, transport.ErrInvalidRecord) {
			t.Errorf("InferenceClassificationPatchBody(%d) error = %v, want ErrInvalidRecord", bad, err)
		}
	}
}

func TestConfirmInferenceClassificationResponse(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name      string
		raw       string
		requested mail.InferenceClassification
		ok        bool
	}{
		{"echoed", `{"inferenceClassification":"other"}`, mail.InferenceClassificationOther, true},
		{"echoed in another case", `{"inferenceClassification":"Focused"}`, mail.InferenceClassificationFocused, true},
		{"other value", `{"inferenceClassification":"focused"}`, mail.InferenceClassificationOther, false},
		{"missing", `{"id":"x"}`, mail.InferenceClassificationOther, false},
		{"null", `{"inferenceClassification":null}`, mail.InferenceClassificationOther, false},
		{"not a string", `{"inferenceClassification":1}`, mail.InferenceClassificationOther, false},
		{"unlisted", `{"inferenceClassification":"primary"}`, mail.InferenceClassificationOther, false},
		{"not json", `nope`, mail.InferenceClassificationOther, false},
		{"empty", ``, mail.InferenceClassificationOther, false},
	}
	for _, tc := range cases {
		got, err := wire.ConfirmInferenceClassificationResponse([]byte(tc.raw), tc.requested)
		if tc.ok {
			if err != nil || got != tc.requested {
				t.Errorf("%s: = (%v, %v), want %v", tc.name, got, err, tc.requested)
			}
			continue
		}
		if !errors.Is(err, transport.ErrMessageUpdateOutcomeUnknown) {
			t.Errorf("%s: error = %v, want ErrMessageUpdateOutcomeUnknown", tc.name, err)
		}
	}
}

func syntheticOverride(t *testing.T, address string, name shared.Option[string], classifyAs mail.InferenceClassification) mail.SenderClassificationOverride {
	t.Helper()
	sender, err := mail.ParseRecipient(address)
	if err != nil {
		t.Fatal(err)
	}
	override, err := mail.NewSenderClassificationOverride(sender, name, classifyAs)
	if err != nil {
		t.Fatal(err)
	}
	return override
}

func TestEncodeSenderClassificationOverrideRequest(t *testing.T) {
	t.Parallel()
	withName := syntheticOverride(t, "sender@example.test", shared.Some("Synthetic Sender"), mail.InferenceClassificationOther)
	raw, err := wire.EncodeSenderClassificationOverrideRequest(withName)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != `{"classifyAs":"other","senderEmailAddress":{"address":"sender@example.test","name":"Synthetic Sender"}}` {
		t.Fatalf("body = %s", raw)
	}

	noName := syntheticOverride(t, "sender@example.test", shared.None[string](), mail.InferenceClassificationFocused)
	raw, err = wire.EncodeSenderClassificationOverrideRequest(noName)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != `{"classifyAs":"focused","senderEmailAddress":{"address":"sender@example.test"}}` {
		t.Fatalf("body without a name = %s", raw)
	}

	if _, err := wire.EncodeSenderClassificationOverrideRequest(mail.SenderClassificationOverride{}); !errors.Is(err, transport.ErrInvalidRecord) {
		t.Fatalf("zero override error = %v, want ErrInvalidRecord", err)
	}
}

func TestConfirmSenderClassificationOverrideResponse(t *testing.T) {
	t.Parallel()
	override := syntheticOverride(t, "Sender@Example.test", shared.None[string](), mail.InferenceClassificationOther)
	cases := []struct {
		name string
		raw  string
		ok   bool
	}{
		{"created echo", `{"id":"o1","classifyAs":"other","senderEmailAddress":{"name":"n","address":"sender@example.test"}}`, true},
		{"address compared without case", `{"classifyAs":"Other","senderEmailAddress":{"address":"SENDER@EXAMPLE.TEST"}}`, true},
		{"other classification", `{"classifyAs":"focused","senderEmailAddress":{"address":"sender@example.test"}}`, false},
		{"other sender", `{"classifyAs":"other","senderEmailAddress":{"address":"someone-else@example.test"}}`, false},
		{"missing classification", `{"senderEmailAddress":{"address":"sender@example.test"}}`, false},
		{"missing sender", `{"classifyAs":"other"}`, false},
		{"missing address", `{"classifyAs":"other","senderEmailAddress":{"name":"n"}}`, false},
		{"classification not a string", `{"classifyAs":2,"senderEmailAddress":{"address":"sender@example.test"}}`, false},
		{"not json", `{`, false},
		{"empty", ``, false},
	}
	for _, tc := range cases {
		got, err := wire.ConfirmSenderClassificationOverrideResponse([]byte(tc.raw), override)
		if tc.ok {
			if err != nil || got != mail.InferenceClassificationOther {
				t.Errorf("%s: = (%v, %v)", tc.name, got, err)
			}
			continue
		}
		if !errors.Is(err, transport.ErrSenderClassificationOutcomeUnknown) {
			t.Errorf("%s: error = %v, want ErrSenderClassificationOutcomeUnknown", tc.name, err)
		}
		if err != nil && strings.Contains(err.Error(), "example.test") {
			t.Errorf("%s: error %q leaks an address", tc.name, err)
		}
	}
}

func TestAPI_InferenceClassificationWritesUseV1AndSendOneRequestEach(t *testing.T) {
	t.Parallel()

	var patches, posts atomic.Int32
	var patchBody, postBody string
	_, api := newWireTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		switch {
		case r.Method == http.MethodPatch && r.URL.Path == "/v1.0/me/messages/msg-1":
			patches.Add(1)
			patchBody = string(raw)
			_, _ = w.Write([]byte(`{"inferenceClassification":"other"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v1.0/me/inferenceClassification/overrides":
			posts.Add(1)
			postBody = string(raw)
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"classifyAs":"other","senderEmailAddress":{"address":"sender@example.test"}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	tok := syntheticToken(t)
	ctx := context.Background()

	got, err := api.SetMessageInferenceClassification(ctx, mustMessageID(t, "msg-1"), mail.InferenceClassificationOther, tok)
	if err != nil || got != mail.InferenceClassificationOther {
		t.Fatalf("SetMessageInferenceClassification = (%v, %v)", got, err)
	}
	if patches.Load() != 1 || patchBody != `{"inferenceClassification":"other"}` {
		t.Fatalf("PATCH count = %d, body = %s", patches.Load(), patchBody)
	}

	override := syntheticOverride(t, "sender@example.test", shared.None[string](), mail.InferenceClassificationOther)
	got, err = api.SetSenderInferenceClassificationOverride(ctx, override, tok)
	if err != nil || got != mail.InferenceClassificationOther {
		t.Fatalf("SetSenderInferenceClassificationOverride = (%v, %v)", got, err)
	}
	if posts.Load() != 1 || !strings.Contains(postBody, `"classifyAs":"other"`) {
		t.Fatalf("POST count = %d, body = %s", posts.Load(), postBody)
	}
}

func TestAPI_InferenceClassificationWritesRefuseWhatTheyCannotConfirm(t *testing.T) {
	t.Parallel()

	_, api := newWireTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPatch:
			_, _ = w.Write([]byte(`{"inferenceClassification":"focused"}`))
		default:
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"classifyAs":"other","senderEmailAddress":{"address":"another@example.test"}}`))
		}
	}))
	tok := syntheticToken(t)
	ctx := context.Background()

	if _, err := api.SetMessageInferenceClassification(ctx, mustMessageID(t, "msg-1"), mail.InferenceClassificationOther, tok); !errors.Is(err, transport.ErrMessageUpdateOutcomeUnknown) {
		t.Fatalf("mismatched PATCH echo error = %v", err)
	}
	override := syntheticOverride(t, "sender@example.test", shared.None[string](), mail.InferenceClassificationOther)
	if _, err := api.SetSenderInferenceClassificationOverride(ctx, override, tok); !errors.Is(err, transport.ErrSenderClassificationOutcomeUnknown) {
		t.Fatalf("mismatched override echo error = %v", err)
	}
	if _, err := api.SetMessageInferenceClassification(ctx, mustMessageID(t, "msg-1"), 0, tok); !errors.Is(err, transport.ErrInvalidRecord) {
		t.Fatalf("invalid classification error = %v", err)
	}
	if _, err := api.SetSenderInferenceClassificationOverride(ctx, mail.SenderClassificationOverride{}, tok); !errors.Is(err, transport.ErrInvalidRecord) {
		t.Fatalf("zero override error = %v", err)
	}
}
