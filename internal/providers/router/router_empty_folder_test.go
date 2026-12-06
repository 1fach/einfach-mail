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

func TestRouter_EmptyFolderNeedsItsOwnCapabilityBeforeDispatch(t *testing.T) {
	t.Parallel()
	accountID := applicationtest.AccountID("empty-acct")
	folderID, _ := shared.NewFolderID("deleted")
	folder := domainmail.NewFolderReference(accountID, folderID)

	for name, tc := range map[string]struct {
		caps     domainaccount.MailCapabilities
		wantErr  error
		wantSent int
	}{
		"deleting one message permanently is not permission to empty the folder": {
			caps:    domainaccount.NewMailCapabilities(domainaccount.MailActionPermanentDelete, domainaccount.MailActionDelete),
			wantErr: appshared.ErrUnsupportedOperation,
		},
		"read-only": {
			caps:    domainaccount.ReadOnlyMailCapabilities().Mail(),
			wantErr: appshared.ErrUnsupportedOperation,
		},
		"empty declared": {
			caps:     domainaccount.NewMailCapabilities(domainaccount.MailActionEmptyDeletedItems),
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

			_, err := r.EmptyFolder(context.Background(), folder)

			if !errors.Is(err, tc.wantErr) || (tc.wantErr == nil && err != nil) {
				t.Fatalf("EmptyFolder() error = %v, want %v", err, tc.wantErr)
			}
			if got := backend.MailProvider.Count("EmptyFolder"); got != tc.wantSent {
				t.Fatalf("backend saw %d empties, want %d", got, tc.wantSent)
			}
		})
	}
}
