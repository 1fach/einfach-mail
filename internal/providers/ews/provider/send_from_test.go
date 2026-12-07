package provider_test

import (
	"errors"
	"sync"
	"testing"

	appaccount "einfach-mail/internal/application/account"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/ews/provider"
	"einfach-mail/internal/providers/ews/wire"
)

// Sending from an alias is a Microsoft Graph feature here. EWS has no tested
// equivalent, so no Exchange version offers it.
func TestCapabilitiesForVersion_NeverOffersSendFromAlias(t *testing.T) {
	t.Parallel()
	versions := []wire.Version{wire.Exchange2007SP1 - 1, wire.MaxVersion + 1}
	for v := wire.Exchange2007SP1; v <= wire.MaxVersion; v++ {
		versions = append(versions, v)
	}
	for _, v := range versions {
		if provider.CapabilitiesForVersion(v).Mail().Supports(domainaccount.MailActionSendFromAlias) {
			t.Errorf("version %v must not support SendFromAlias", v)
		}
	}
}

func TestAliasSendsAreUnsupportedAndNeverReachTheServer(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var actions []string
	var srv *syntheticEWS
	base := defaultBootstrapHandler(&srv)
	srv = newSyntheticEWS(t, profile2016, false, func(action, reqVersion, body string) (int, string) {
		mu.Lock()
		actions = append(actions, action)
		mu.Unlock()
		return base(action, reqVersion, body)
	})
	prov, _, _, accountID := connectSyntheticProvider(t, srv, appaccount.EwsAuthBasic)
	mu.Lock()
	before := len(actions)
	mu.Unlock()

	alias, _ := domainmail.ParseRecipient("billing@example.test")
	to, _ := domainmail.ParseRecipient("bob@example.test")
	subject, _ := domainmail.ParseSubject("Hello")
	folderID, _ := domainshared.NewFolderID("inbox-id")
	messageID, _ := domainshared.NewMessageID("m1")
	source := domainmail.NewReplySource(domainmail.NewFolderReference(accountID, folderID), messageID)
	forwardTo, err := domainmail.NewRecipients([]domainmail.Recipient{to})
	if err != nil {
		t.Fatal(err)
	}
	replyAllTo, err := domainmail.NewReplyAllRecipients([]domainmail.Recipient{to}, nil)
	if err != nil {
		t.Fatal(err)
	}

	if senders, err := prov.VerifiedSenders(t.Context(), accountID); senders != nil || !errors.Is(err, appshared.ErrUnsupportedOperation) {
		t.Errorf("VerifiedSenders = (%v, %v), want (nil, ErrUnsupportedOperation)", senders, err)
	}
	if err := prov.SendMail(t.Context(), accountID, domainmail.NewDraft(to, subject, "body").WithFrom(alias)); !errors.Is(err, appshared.ErrUnsupportedOperation) {
		t.Errorf("SendMail error = %v, want ErrUnsupportedOperation", err)
	}
	if err := prov.ReplyToMessage(t.Context(), accountID, domainmail.NewReplyDraft(source, "body").WithFrom(alias)); !errors.Is(err, appshared.ErrUnsupportedOperation) {
		t.Errorf("ReplyToMessage error = %v, want ErrUnsupportedOperation", err)
	}
	replyAll := domainmail.NewReplyAllDraft(source, replyAllTo, domainmail.NewPlainTextBody("body")).WithFrom(alias)
	if _, err := prov.CreateReplyAllDraft(t.Context(), accountID, replyAll); !errors.Is(err, appshared.ErrUnsupportedOperation) {
		t.Errorf("CreateReplyAllDraft error = %v, want ErrUnsupportedOperation", err)
	}
	forward := domainmail.NewForwardDraft(source, forwardTo, domainmail.NewPlainTextBody("fyi")).WithFrom(alias).
		Compose(domainmail.NewForwardSourceText(domainmail.ForwardHeaders{}, domainmail.NewPlainTextBody("original")))
	if _, err := prov.CreateForwardDraft(t.Context(), accountID, forward); !errors.Is(err, appshared.ErrUnsupportedOperation) {
		t.Errorf("CreateForwardDraft error = %v, want ErrUnsupportedOperation", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(actions) != before {
		t.Fatalf("unsupported alias sends reached the server: %v", actions[before:])
	}
}
