package router_test

import (
	"context"
	"errors"
	"testing"

	appaccount "einfach-mail/internal/application/account"
	"einfach-mail/internal/application/applicationtest"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	"einfach-mail/internal/providers/router"
)

func TestRouter_ContactsNeedTheirOwnCapabilityBeforeDispatch(t *testing.T) {
	t.Parallel()
	accountID := applicationtest.AccountID("contacts-acct")

	for name, tc := range map[string]struct {
		caps     domainaccount.MailCapabilities
		wantErr  error
		wantSent int
	}{
		"other actions are not permission to read contacts": {
			caps: domainaccount.NewMailCapabilities(
				domainaccount.MailActionSetReadState, domainaccount.MailActionSetCategories, domainaccount.MailActionSearchServer,
			),
			wantErr: appshared.ErrUnsupportedOperation,
		},
		"read-only": {
			caps:    domainaccount.ReadOnlyMailCapabilities().Mail(),
			wantErr: appshared.ErrUnsupportedOperation,
		},
		"contacts declared": {
			caps:     domainaccount.NewMailCapabilities(domainaccount.MailActionReadContacts),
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

			_, err := r.ListContacts(context.Background(), accountID)
			if !errors.Is(err, tc.wantErr) || (tc.wantErr == nil && err != nil) {
				t.Fatalf("error = %v, want %v", err, tc.wantErr)
			}
			if got := backend.MailProvider.Count("ListContacts"); got != tc.wantSent {
				t.Fatalf("backend saw %d contact reads, want %d", got, tc.wantSent)
			}
		})
	}
}

func TestRouter_ContactsRefuseWithoutAConnectedAccount(t *testing.T) {
	t.Parallel()
	accountID := applicationtest.AccountID("contacts-acct")
	backend := newFakeBackend(appaccount.ProviderMicrosoftGraph, accountID,
		domainaccount.NewCapabilities(domainaccount.NewMailCapabilities(domainaccount.MailActionReadContacts), domainaccount.ViewOnlyCalendarCapabilities()))
	r := router.NewAccountProviderRouter(backend, nil, true)

	if _, err := r.ListContacts(context.Background(), accountID); err == nil {
		t.Fatal("a router with no active account read contacts")
	}
	if backend.MailProvider.Count("ListContacts") != 0 {
		t.Fatal("the backend was reached without an active account")
	}
}
