package mail_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"einfach-mail/internal/application/applicationtest"
	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

func syntheticRecipients() domainmail.MessageRecipients {
	return domainmail.NewMessageRecipients(
		[]domainmail.RecipientEntry{{Name: "Ada Lin", Address: "ada@example.test"}},
		[]domainmail.RecipientEntry{{Name: "Elena Rostova", Address: "elena@example.test"}},
		[]domainmail.RecipientEntry{{Address: "hidden@example.test"}, {}},
	)
}

// describe lists each addressee as "name <address>" and the unlisted count, so
// a test compares recipients without printing them through a redacting type.
func describe(recipients domainmail.MessageRecipients) []string {
	var lines []string
	for _, group := range []struct {
		label string
		list  []domainmail.Addressee
	}{{"to", recipients.To()}, {"cc", recipients.Cc()}, {"bcc", recipients.Bcc()}} {
		for _, addressee := range group.list {
			address := ""
			if value, ok := addressee.Address().Get(); ok {
				address = value.Value()
			}
			lines = append(lines, group.label+" "+addressee.Name()+" <"+address+">")
		}
	}
	return append(lines, fmt.Sprintf("unlisted %d", recipients.Unlisted()))
}

func TestOpenMessageFetchesRecipientsWithTheBodyAndCachesBoth(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	f.provider.Recipients = syntheticRecipients()

	opened, err := f.workflow.OpenMessage(context.Background(), f.inbox, f.message)
	if err != nil || opened.LoadedFromCache() {
		t.Fatalf("OpenMessage() loaded from cache %t, error %v", opened.LoadedFromCache(), err)
	}
	if got, want := describe(opened.Recipients()), describe(f.provider.Recipients); !slices.Equal(got, want) {
		t.Fatalf("opened recipients = %v, want %v", got, want)
	}
	_, content, _ := f.cache.Entry(f.inbox, f.message)
	stored, ok := content.Get()
	if !ok || !slices.Equal(describe(stored.Recipients()), describe(f.provider.Recipients)) {
		t.Fatal("the fetched recipients were not cached with the body")
	}
	if got := f.provider.Count("FetchMessageContent"); got != 1 {
		t.Fatalf("FetchMessageContent calls = %d, want 1", got)
	}
}

func TestOpenMessageWithCachedContentMakesNoProviderCall(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	cachedID := applicationtest.MessageID("cached")
	f.cache.SeedMessageContent(
		applicationtest.Message(f.inbox, cachedID, domainmail.ReadStateRead),
		domainshared.Some(domainmail.NewMessageContent(
			domainmail.NewMessageBody(domainmail.BodyTypeText, "synthetic cached body"),
			syntheticRecipients(),
		)),
	)
	before := f.provider.Calls()

	opened, err := f.workflow.OpenMessage(context.Background(), f.inbox, cachedID)
	if err != nil || !opened.LoadedFromCache() {
		t.Fatalf("OpenMessage() loaded from cache %t, error %v", opened.LoadedFromCache(), err)
	}
	if got, want := describe(opened.Recipients()), describe(syntheticRecipients()); !slices.Equal(got, want) {
		t.Fatalf("cached recipients = %v, want %v", got, want)
	}
	if _, err := f.workflow.LoadMessageHTML(context.Background(), f.inbox, cachedID); err != nil {
		t.Fatalf("LoadMessageHTML() error = %v", err)
	}
	if after := f.provider.Calls(); len(after) != len(before) {
		t.Fatalf("opening a cached message called the provider: %v", after[len(before):])
	}
}

func TestOpenSearchHitGivesTheRecipientsAndStoresNothing(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).withServerSearch().synced(t)
	f.provider.Recipients = syntheticRecipients()
	hit := uncachedHit(f, "remote-only")
	cacheCalls := len(f.cache.Calls())

	opened, err := f.workflow.OpenSearchHit(context.Background(), hit)
	if err != nil {
		t.Fatalf("OpenSearchHit() error = %v", err)
	}
	if got, want := describe(opened.Recipients()), describe(f.provider.Recipients); !slices.Equal(got, want) {
		t.Fatalf("hit recipients = %v, want %v", got, want)
	}
	if after := f.cache.Calls(); len(after) != cacheCalls {
		t.Fatalf("OpenSearchHit called the cache: %v", after[cacheCalls:])
	}
	if _, _, found := f.cache.Entry(f.inbox, hit.Message.ID()); found {
		t.Fatal("OpenSearchHit stored the message")
	}
}

func TestMoveAndCopyKeepTheCachedContentWithItsRecipients(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	movedID, copiedID := applicationtest.MessageID("to-move"), applicationtest.MessageID("to-copy")
	content := domainmail.NewMessageContent(
		domainmail.NewMessageBody(domainmail.BodyTypeHTML, "<p>synthetic</p>"),
		syntheticRecipients(),
	)
	for _, id := range []domainshared.MessageID{movedID, copiedID} {
		f.cache.SeedMessageContent(applicationtest.Message(f.inbox, id, domainmail.ReadStateRead), domainshared.Some(content))
	}

	if _, err := f.workflow.MoveMessage(context.Background(), f.inbox, movedID, f.custom); err != nil {
		t.Fatalf("MoveMessage() error = %v", err)
	}
	if _, err := f.workflow.CopyMessage(context.Background(), f.inbox, copiedID, f.custom); err != nil {
		t.Fatalf("CopyMessage() error = %v", err)
	}
	for name, entry := range map[string]struct {
		folder domainmail.FolderReference
		id     domainshared.MessageID
	}{
		"moved":  {f.custom, movedID},
		"copied": {f.custom, applicationtest.MessageID("copy-of-" + copiedID.Value())},
	} {
		_, got, found := f.cache.Entry(entry.folder, entry.id)
		stored, ok := got.Get()
		if !found || !ok || stored.Body().Content() != "<p>synthetic</p>" ||
			!slices.Equal(describe(stored.Recipients()), describe(syntheticRecipients())) {
			t.Errorf("%s message: found %v, content %v, want its body and recipients in the destination", name, found, ok)
		}
	}
}

func TestOpenMessageFailsWhenTheContentCannotBeCached(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	f.cache.Fail("StoreMessageContent", appshared.ErrCacheUnavailable)

	opened, err := f.workflow.OpenMessage(context.Background(), f.inbox, f.message)
	if !errors.Is(err, appshared.ErrCacheUnavailable) {
		t.Fatalf("OpenMessage() error = %v, want ErrCacheUnavailable", err)
	}
	if opened.Message().ID() == f.message {
		t.Fatal("OpenMessage() returned a message although caching its content failed")
	}
}
