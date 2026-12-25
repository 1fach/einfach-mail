package mail_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"einfach-mail/internal/application/applicationtest"
	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

func recipientContent(body string, recipients domainmail.MessageRecipients) domainmail.MessageContent {
	return domainmail.NewMessageContent(domainmail.NewMessageBody(domainmail.BodyTypeText, body), recipients)
}

// describeRecipients renders the lists exactly, so a test compares what a read
// returns with what was stored without printing a redacted type.
func describeRecipients(recipients domainmail.MessageRecipients) string {
	encoded, err := json.Marshal(map[string]any{
		"to": describeAddressees(recipients.To()), "cc": describeAddressees(recipients.Cc()),
		"bcc": describeAddressees(recipients.Bcc()), "unlisted": recipients.Unlisted(),
	})
	if err != nil {
		panic(err)
	}
	return string(encoded)
}

func describeAddressees(addressees []domainmail.Addressee) [][2]string {
	described := make([][2]string, 0, len(addressees))
	for _, addressee := range addressees {
		address := ""
		if value, ok := addressee.Address().Get(); ok {
			address = value.Value()
		}
		described = append(described, [2]string{addressee.Name(), address})
	}
	return described
}

func untrustedRecipients() domainmail.MessageRecipients {
	return domainmail.NewMessageRecipients(
		[]domainmail.RecipientEntry{
			{Name: "Ada\u202eLin \u2066x\u2069", Address: " ADA@Example.test "},
			{Name: "Name Only"},
			{Name: strings.Repeat("N", 400), Address: "long@example.test"},
		},
		[]domainmail.RecipientEntry{{Address: "address-only@example.test"}, {Name: "Legacy", Address: "/O=EXAMPLE/CN=LEGACY"}, {Address: "/O=EXAMPLE/CN=NONAME"}, {}},
		[]domainmail.RecipientEntry{{Name: "Quoted, \"Name\" <a&b>", Address: "bcc@example.test"}},
	)
}

// plantContent writes raw column values around the codec, as damage would.
func (e *mailTestEnv) plantContent(t *testing.T, id, recipients string) {
	t.Helper()
	res, err := e.accountDB.DB().ExecContext(
		context.Background(),
		`UPDATE mail_messages SET body_type = 'text', body_content = 'body', recipients_json = ?2 WHERE message_id = ?1`,
		id, recipients,
	)
	if err != nil {
		t.Fatalf("plant the value: %v", err)
	}
	if affected, err := res.RowsAffected(); err != nil || affected != 1 {
		t.Fatalf("planted %d rows (%v), want 1", affected, err)
	}
}

func (e *mailTestEnv) rawRecipients(t *testing.T, folder domainmail.FolderReference, id string) (body, recipients *string) {
	t.Helper()
	err := e.accountDB.DB().QueryRowContext(
		context.Background(),
		`SELECT body_content, recipients_json FROM mail_messages WHERE folder_id = ?1 AND message_id = ?2`,
		folder.FolderID().Value(), id,
	).Scan(&body, &recipients)
	if err != nil {
		t.Fatalf("read raw content: %v", err)
	}
	return body, recipients
}

func TestStoredRecipientsReadBackExactlyWithSanitizedNames(t *testing.T) {
	t.Parallel()
	env := newMailTestEnv(t)
	ctx := context.Background()
	id := applicationtest.MessageID("m1")
	inbox := seedFolderWithMessage(t, env, "inbox", id, false)
	stored := untrustedRecipients()
	if stored.Unlisted() != 2 {
		t.Fatalf("fixture unlisted = %d, want 2 (a legacy address with no name, and an empty entry)", stored.Unlisted())
	}

	if err := env.cache.StoreMessageContent(ctx, inbox, id, recipientContent("synthetic body", stored)); err != nil {
		t.Fatalf("StoreMessageContent: %v", err)
	}
	cached, found, err := env.reopen(t).ReadMessage(ctx, inbox, id)
	if err != nil || !found {
		t.Fatalf("ReadMessage = (%v, %v)", found, err)
	}
	content, ok := cached.Content.Get()
	if !ok || content.Body().Content() != "synthetic body" {
		t.Fatalf("content = (%v, %v), want the stored body", content, ok)
	}
	if got, want := describeRecipients(content.Recipients()), describeRecipients(stored); got != want {
		t.Fatalf("read recipients differ from the stored ones:\n got %s\nwant %s", got, want)
	}
	if name := describeAddressees(content.Recipients().To())[0][0]; name != "Ada Lin x" {
		t.Fatalf("first name = %q, want the sanitized name", name)
	}
}

func TestEmptyRecipientsAreStoredWithTheBody(t *testing.T) {
	t.Parallel()
	env := newMailTestEnv(t)
	ctx := context.Background()
	id := applicationtest.MessageID("m1")
	inbox := seedFolderWithMessage(t, env, "inbox", id, false)
	if err := env.cache.StoreMessageContent(ctx, inbox, id, recipientContent("body", domainmail.MessageRecipients{})); err != nil {
		t.Fatalf("StoreMessageContent: %v", err)
	}
	if _, raw := env.rawRecipients(t, inbox, id.Value()); raw == nil || *raw != `{"to":[],"cc":[],"bcc":[],"unlisted":0}` {
		t.Fatalf("stored recipients = %v, want the empty document", raw)
	}
	cached, _, err := env.cache.ReadMessage(ctx, inbox, id)
	if content, ok := cached.Content.Get(); err != nil || !ok || describeRecipients(content.Recipients()) != describeRecipients(domainmail.MessageRecipients{}) {
		t.Fatalf("ReadMessage = (%v, %v, %v), want empty recipients", content, ok, err)
	}
}

func TestADeltaUpsertClearsTheBodyAndTheRecipientsTogether(t *testing.T) {
	t.Parallel()
	env := newMailTestEnv(t)
	ctx := context.Background()
	id := applicationtest.MessageID("m1")
	inbox := seedFolderWithMessage(t, env, "inbox", id, false)
	if err := env.cache.StoreMessageContent(ctx, inbox, id, recipientContent("body", untrustedRecipients())); err != nil {
		t.Fatalf("StoreMessageContent: %v", err)
	}
	state, err := env.cache.EnsureFolderSyncState(ctx, inbox, time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("EnsureFolderSyncState: %v", err)
	}

	echo := domainmail.NewDeltaPage(
		[]domainmail.DeltaChange{makeUpsert(id, "Original", time.Date(2030, 1, 1, 1, 0, 0, 0, time.UTC), domainmail.ReadStateRead, "")},
		domainmail.CompletedDeltaRound(domainmail.NewDeltaLink("https://example.test/d2")),
	)
	if _, err := env.cache.CommitMessageDeltaPage(ctx, inbox, state, echo, time.Date(2030, 1, 1, 2, 0, 0, 0, time.UTC)); err != nil {
		t.Fatalf("CommitMessageDeltaPage: %v", err)
	}
	if body, recipients := env.rawRecipients(t, inbox, id.Value()); body != nil || recipients != nil {
		t.Fatalf("after a server echo, body %v and recipients %v remain, want both cleared", body != nil, recipients != nil)
	}
}

func TestMoveAndCopyCarryTheRecipientsWithTheBody(t *testing.T) {
	t.Parallel()
	env := newMailTestEnv(t)
	ctx := context.Background()
	srcID, copyID, movedID := applicationtest.MessageID("src"), applicationtest.MessageID("copy"), applicationtest.MessageID("moved")
	inbox := seedFolderWithMessage(t, env, "inbox", srcID, false)
	dest := applicationtest.FolderRef(env.accountID, "dest")
	stored := untrustedRecipients()
	if err := env.cache.StoreMessageContent(ctx, inbox, srcID, recipientContent("body", stored)); err != nil {
		t.Fatalf("StoreMessageContent: %v", err)
	}

	if err := env.cache.CopyCachedMessage(ctx, inbox, dest, srcID, copyID); err != nil {
		t.Fatalf("CopyCachedMessage: %v", err)
	}
	if err := env.cache.MoveCachedMessage(ctx, inbox, dest, srcID, movedID); err != nil {
		t.Fatalf("MoveCachedMessage: %v", err)
	}
	for _, id := range []domainshared.MessageID{copyID, movedID} {
		cached, found, err := env.cache.ReadMessage(ctx, dest, id)
		content, ok := cached.Content.Get()
		if err != nil || !found || !ok || describeRecipients(content.Recipients()) != describeRecipients(stored) {
			t.Errorf("%v in the destination = (found %v, content %v, err %v), want the body and its recipients", id, found, ok, err)
		}
	}
}

func TestAMergeKeepsTheDestinationsBodyWithTheDestinationsRecipients(t *testing.T) {
	t.Parallel()
	env := newMailTestEnv(t)
	ctx := context.Background()
	srcID, dstID := applicationtest.MessageID("src"), applicationtest.MessageID("dst")
	inbox := seedFolderWithMessage(t, env, "inbox", srcID, false)
	dest := applicationtest.FolderRef(env.accountID, "dest")
	sourceRecipients := domainmail.NewMessageRecipients([]domainmail.RecipientEntry{{Name: "Source", Address: "source@example.test"}}, nil, nil)
	destinationRecipients := domainmail.NewMessageRecipients([]domainmail.RecipientEntry{{Name: "Destination", Address: "destination@example.test"}}, nil, nil)
	if err := env.cache.StoreMessageContent(ctx, inbox, srcID, recipientContent("source body", sourceRecipients)); err != nil {
		t.Fatalf("StoreMessageContent(source): %v", err)
	}
	if err := env.cache.CopyCachedMessage(ctx, inbox, dest, srcID, dstID); err != nil {
		t.Fatalf("CopyCachedMessage: %v", err)
	}
	if err := env.cache.StoreMessageContent(ctx, dest, dstID, recipientContent("destination body", destinationRecipients)); err != nil {
		t.Fatalf("StoreMessageContent(destination): %v", err)
	}

	if err := env.cache.MoveCachedMessage(ctx, inbox, dest, srcID, dstID); err != nil {
		t.Fatalf("MoveCachedMessage: %v", err)
	}
	cached, _, err := env.cache.ReadMessage(ctx, dest, dstID)
	content, ok := cached.Content.Get()
	if err != nil || !ok || content.Body().Content() != "destination body" ||
		describeRecipients(content.Recipients()) != describeRecipients(destinationRecipients) {
		t.Fatalf("merged content = (%v, %v), want the destination's body with its own recipients", ok, err)
	}
}

func TestCorruptStoredRecipientsAreCacheInvalidDataWithoutLeakingThem(t *testing.T) {
	t.Parallel()
	over := make([]string, domainmail.MaxListedRecipients+1)
	for i := range over {
		over[i] = fmt.Sprintf(`{"name":"","address":"leak%d@example.test"}`, i)
	}
	const entry = `{"name":"Leak Name","address":"leak@example.test"}`
	corrupt := map[string]string{
		"not JSON":                  `leak@example.test`,
		"no keys":                   `{}`,
		"null lists":                `{"to":null,"cc":null,"bcc":null,"unlisted":0}`,
		"unknown key":               `{"to":[` + entry + `],"cc":[],"bcc":[],"unlisted":0,"extra":1}`,
		"trailing document":         `{"to":[` + entry + `],"cc":[],"bcc":[],"unlisted":0} {}`,
		"keys out of order":         `{"cc":[],"to":[` + entry + `],"bcc":[],"unlisted":0}`,
		"negative unlisted":         `{"to":[` + entry + `],"cc":[],"bcc":[],"unlisted":-1}`,
		"fractional unlisted":       `{"to":[` + entry + `],"cc":[],"bcc":[],"unlisted":1.5}`,
		"over the cap":              `{"to":[` + strings.Join(over, ",") + `],"cc":[],"bcc":[],"unlisted":0}`,
		"unsanitized name":          `{"to":[{"name":"Leak\u202eName","address":"leak@example.test"}],"cc":[],"bcc":[],"unlisted":0}`,
		"padded address":            `{"to":[{"name":"Leak Name","address":" leak@example.test"}],"cc":[],"bcc":[],"unlisted":0}`,
		"address that fails":        `{"to":[{"name":"Leak Name","address":"leak at example.test"}],"cc":[],"bcc":[],"unlisted":0}`,
		"entry with nothing":        `{"to":[{"name":"","address":""}],"cc":[],"bcc":[],"unlisted":0}`,
		"invisible name only":       `{"to":[{"name":"\u200b","address":""}],"cc":[],"bcc":[],"unlisted":0}`,
		"name over the rune cap":    `{"to":[{"name":"` + strings.Repeat("x", domainmail.MaxDisplayNameRunes+1) + `","address":""}],"cc":[],"bcc":[],"unlisted":0}`,
		"address as the wrong type": `{"to":[{"name":"Leak Name","address":5}],"cc":[],"bcc":[],"unlisted":0}`,
	}
	for name, raw := range corrupt {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			env := newMailTestEnv(t)
			ctx := context.Background()
			id := applicationtest.MessageID("m1")
			inbox := seedFolderWithMessage(t, env, "inbox", id, false)
			env.plantContent(t, id.Value(), raw)

			_, _, err := env.cache.ReadMessage(ctx, inbox, id)
			if !errors.Is(err, appshared.ErrCacheInvalidData) {
				t.Fatalf("ReadMessage error = %v, want ErrCacheInvalidData", err)
			}
			if strings.Contains(err.Error(), "leak") || strings.Contains(err.Error(), "Leak") {
				t.Fatalf("the error names a stored recipient: %q", err)
			}
		})
	}
}

func TestACorruptRecipientsValueHealsWhenTheServerChangesTheMessage(t *testing.T) {
	t.Parallel()
	env := newMailTestEnv(t)
	ctx := context.Background()
	id := applicationtest.MessageID("m1")
	inbox := seedFolderWithMessage(t, env, "inbox", id, false)
	env.plantContent(t, id.Value(), `{}`)
	if _, _, err := env.cache.ReadMessage(ctx, inbox, id); !errors.Is(err, appshared.ErrCacheInvalidData) {
		t.Fatalf("ReadMessage error = %v, want ErrCacheInvalidData", err)
	}
	state, err := env.cache.EnsureFolderSyncState(ctx, inbox, time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("EnsureFolderSyncState: %v", err)
	}
	echo := domainmail.NewDeltaPage(
		[]domainmail.DeltaChange{makeUpsert(id, "Original", time.Date(2030, 1, 1, 1, 0, 0, 0, time.UTC), domainmail.ReadStateRead, "")},
		domainmail.CompletedDeltaRound(domainmail.NewDeltaLink("https://example.test/d2")),
	)
	if _, err := env.cache.CommitMessageDeltaPage(ctx, inbox, state, echo, time.Date(2030, 1, 1, 2, 0, 0, 0, time.UTC)); err != nil {
		t.Fatalf("CommitMessageDeltaPage: %v", err)
	}
	cached, found, err := env.cache.ReadMessage(ctx, inbox, id)
	if err != nil || !found || cached.Content.IsSome() {
		t.Fatalf("after the server change ReadMessage = (found %v, content %v, err %v), want the row readable with no content", found, cached.Content.IsSome(), err)
	}
	if err := env.cache.StoreMessageContent(ctx, inbox, id, recipientContent("body", untrustedRecipients())); err != nil {
		t.Fatalf("StoreMessageContent: %v", err)
	}
	if _, _, err := env.cache.ReadMessage(ctx, inbox, id); err != nil {
		t.Fatalf("ReadMessage after the next open: %v", err)
	}
}

func TestAMissingMessageRefusesContent(t *testing.T) {
	t.Parallel()
	env := newMailTestEnv(t)
	inbox := seedFolderWithMessage(t, env, "inbox", applicationtest.MessageID("m1"), false)
	err := env.cache.StoreMessageContent(context.Background(), inbox, applicationtest.MessageID("absent"), recipientContent("body", untrustedRecipients()))
	if !errors.Is(err, appmail.ErrMessageNotCached) {
		t.Fatalf("StoreMessageContent(absent) = %v, want ErrMessageNotCached", err)
	}
}
