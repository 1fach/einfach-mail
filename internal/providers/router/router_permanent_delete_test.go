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

func TestRouter_PermanentDeleteNeedsItsOwnCapabilityBeforeDispatch(t *testing.T) {
	t.Parallel()
	accountID := applicationtest.AccountID("perm-acct")
	folderID, _ := shared.NewFolderID("deleted")
	folder := domainmail.NewFolderReference(accountID, folderID)
	msgID := applicationtest.MessageID("m1")

	for name, tc := range map[string]struct {
		caps     domainaccount.MailCapabilities
		wantErr  error
		wantSent int
	}{
		"move to Deleted Items alone is not permission to purge": {
			caps:    domainaccount.NewMailCapabilities(domainaccount.MailActionDelete, domainaccount.MailActionMove),
			wantErr: appshared.ErrUnsupportedOperation,
		},
		"read-only": {
			caps:    domainaccount.ReadOnlyMailCapabilities().Mail(),
			wantErr: appshared.ErrUnsupportedOperation,
		},
		"permanent delete declared": {
			caps:     domainaccount.NewMailCapabilities(domainaccount.MailActionPermanentDelete),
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

			err := r.PermanentDeleteMessage(context.Background(), folder, msgID)

			if !errors.Is(err, tc.wantErr) || (tc.wantErr == nil && err != nil) {
				t.Fatalf("PermanentDeleteMessage() error = %v, want %v", err, tc.wantErr)
			}
			if got := backend.MailProvider.Count("PermanentDeleteMessage"); got != tc.wantSent {
				t.Fatalf("backend saw %d permanent deletes, want %d", got, tc.wantSent)
			}
		})
	}
}
