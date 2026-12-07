package router_test

import (
	"context"
	"errors"
	"testing"

	appaccount "einfach-mail/internal/application/account"
	"einfach-mail/internal/application/applicationtest"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/router"
)

func TestRouter_InferenceClassificationNeedsItsOwnCapabilityBeforeDispatch(t *testing.T) {
	t.Parallel()
	accountID := applicationtest.AccountID("class-acct")
	folderID, _ := shared.NewFolderID("inbox")
	folder := domainmail.NewFolderReference(accountID, folderID)
	msgID := applicationtest.MessageID("m1")
	sender := applicationtest.Must(domainmail.ParseRecipient("sender@example.test"))
	override := applicationtest.Must(domainmail.NewSenderClassificationOverride(sender, shared.None[string](), domainmail.InferenceClassificationOther))

	for name, tc := range map[string]struct {
		caps     domainaccount.MailCapabilities
		wantErr  error
		wantSent int
	}{
		"other write actions are not permission to reclassify": {
			caps: domainaccount.NewMailCapabilities(
				domainaccount.MailActionSetReadState, domainaccount.MailActionMove, domainaccount.MailActionEmptyDeletedItems,
			),
			wantErr: appshared.ErrUnsupportedOperation,
		},
		"read-only": {
			caps:    domainaccount.ReadOnlyMailCapabilities().Mail(),
			wantErr: appshared.ErrUnsupportedOperation,
		},
		"classification declared": {
			caps:     domainaccount.NewMailCapabilities(domainaccount.MailActionSetInferenceClassification),
			wantSent: 1,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			backend := newFakeBackend(appaccount.ProviderMicrosoftGraph, accountID,
				domainaccount.NewCapabilities(tc.caps, domainaccount.ViewOnlyCalendarCapabilities()))
			r := router.NewAccountProviderRouter(backend, nil, true)
			if _, err := r.ConnectAccount(context.Background(), appaccount.Microsoft365ConnectionRequest(), nil); err != nil {
				t.Fatalf("ConnectAccount: %v", err)
			}

			_, messageErr := r.SetMessageInferenceClassification(context.Background(), folder, msgID, domainmail.InferenceClassificationOther)
			_, overrideErr := r.SetSenderInferenceClassificationOverride(context.Background(), accountID, override)

			for label, err := range map[string]error{"message": messageErr, "override": overrideErr} {
				if !errors.Is(err, tc.wantErr) || (tc.wantErr == nil && err != nil) {
					t.Fatalf("%s error = %v, want %v", label, err, tc.wantErr)
				}
			}
			if got := backend.MailProvider.Count("SetMessageInferenceClassification"); got != tc.wantSent {
				t.Fatalf("backend saw %d message writes, want %d", got, tc.wantSent)
			}
			if got := backend.MailProvider.Count("SetSenderInferenceClassificationOverride"); got != tc.wantSent {
				t.Fatalf("backend saw %d sender rules, want %d", got, tc.wantSent)
			}
		})
	}
}

func TestRouter_InferenceClassificationRefusesWithoutAConnectedAccount(t *testing.T) {
	t.Parallel()
	accountID := applicationtest.AccountID("class-acct")
	folderID, _ := shared.NewFolderID("inbox")
	backend := newFakeBackend(appaccount.ProviderMicrosoftGraph, accountID,
		domainaccount.NewCapabilities(domainaccount.NewMailCapabilities(domainaccount.MailActionSetInferenceClassification), domainaccount.ViewOnlyCalendarCapabilities()))
	r := router.NewAccountProviderRouter(backend, nil, true)

	_, err := r.SetMessageInferenceClassification(context.Background(), domainmail.NewFolderReference(accountID, folderID), applicationtest.MessageID("m1"), domainmail.InferenceClassificationOther)
	if err == nil {
		t.Fatal("a router with no active account dispatched a write")
	}
	if got := backend.MailProvider.Count("SetMessageInferenceClassification"); got != 0 {
		t.Fatalf("backend saw %d writes, want 0", got)
	}
}
