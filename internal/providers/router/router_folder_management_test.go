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

func connectedFolderRouter(
	t *testing.T,
	accountID shared.AccountID,
	caps domainaccount.MailCapabilities,
) (*router.AccountProviderRouter, *fakeBackend) {
	t.Helper()
	backend := newFakeBackend(appaccount.ProviderMicrosoftGraph, accountID,
		domainaccount.NewCapabilities(caps, domainaccount.ViewOnlyCalendarCapabilities()))
	r := router.NewAccountProviderRouter(backend, nil, true)
	if _, err := r.ConnectAccount(context.Background(), appaccount.Microsoft365ConnectionRequest(), nil); err != nil {
		t.Fatalf("ConnectAccount: %v", err)
	}
	return r, backend
}

func TestRouter_DeleteFolderNeedsItsOwnCapabilityBeforeDispatch(t *testing.T) {
	t.Parallel()
	accountID := applicationtest.AccountID("delete-folder-acct")
	folderID, _ := shared.NewFolderID("child")
	folder := domainmail.NewFolderReference(accountID, folderID)

	for name, tc := range map[string]struct {
		caps     domainaccount.MailCapabilities
		wantErr  error
		wantSent int
	}{
		"renaming folders is not permission to delete them": {
			caps:    domainaccount.NewMailCapabilities(domainaccount.MailActionRenameFolder, domainaccount.MailActionMoveFolder, domainaccount.MailActionEmptyFolder),
			wantErr: appshared.ErrUnsupportedOperation,
		},
		"read-only": {
			caps:    domainaccount.ReadOnlyMailCapabilities().Mail(),
			wantErr: appshared.ErrUnsupportedOperation,
		},
		"delete folder declared": {
			caps:     domainaccount.NewMailCapabilities(domainaccount.MailActionDeleteFolder),
			wantSent: 1,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r, backend := connectedFolderRouter(t, accountID, tc.caps)

			err := r.DeleteFolder(context.Background(), accountID, folder)

			if !errors.Is(err, tc.wantErr) || (tc.wantErr == nil && err != nil) {
				t.Fatalf("DeleteFolder() error = %v, want %v", err, tc.wantErr)
			}
			if got := backend.MailProvider.Count("DeleteFolder"); got != tc.wantSent {
				t.Fatalf("backend saw %d deletes, want %d", got, tc.wantSent)
			}
		})
	}
}

func TestRouter_EmptyFolderToDeletedItemsNeedsItsOwnCapabilityBeforeDispatch(t *testing.T) {
	t.Parallel()
	accountID := applicationtest.AccountID("empty-to-deleted-acct")
	sourceID, _ := shared.NewFolderID("drafts")
	deletedID, _ := shared.NewFolderID("deleted")
	source := domainmail.NewFolderReference(accountID, sourceID)
	deleted := domainmail.NewFolderReference(accountID, deletedID)

	for name, tc := range map[string]struct {
		caps     domainaccount.MailCapabilities
		wantErr  error
		wantSent int
	}{
		"emptying Deleted Items permanently is not permission to empty a folder recoverably": {
			caps:    domainaccount.NewMailCapabilities(domainaccount.MailActionEmptyDeletedItems, domainaccount.MailActionDeleteFolder),
			wantErr: appshared.ErrUnsupportedOperation,
		},
		"read-only": {
			caps:    domainaccount.ReadOnlyMailCapabilities().Mail(),
			wantErr: appshared.ErrUnsupportedOperation,
		},
		"empty folder declared": {
			caps:     domainaccount.NewMailCapabilities(domainaccount.MailActionEmptyFolder),
			wantSent: 1,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r, backend := connectedFolderRouter(t, accountID, tc.caps)

			_, err := r.EmptyFolderToDeletedItems(context.Background(), source, deleted)

			if !errors.Is(err, tc.wantErr) || (tc.wantErr == nil && err != nil) {
				t.Fatalf("EmptyFolderToDeletedItems() error = %v, want %v", err, tc.wantErr)
			}
			if got := backend.MailProvider.Count("EmptyFolderToDeletedItems"); got != tc.wantSent {
				t.Fatalf("backend saw %d empties, want %d", got, tc.wantSent)
			}
		})
	}
}

func TestRouter_FolderDeleteAndEmptyRefuseForeignAccountsBeforeDispatch(t *testing.T) {
	t.Parallel()
	accountID := applicationtest.AccountID("active-acct")
	otherID := applicationtest.AccountID("other-acct")
	folderID, _ := shared.NewFolderID("folder")
	deletedID, _ := shared.NewFolderID("deleted")
	caps := domainaccount.NewMailCapabilities(domainaccount.MailActionDeleteFolder, domainaccount.MailActionEmptyFolder)
	r, backend := connectedFolderRouter(t, accountID, caps)

	active := domainmail.NewFolderReference(accountID, folderID)
	foreign := domainmail.NewFolderReference(otherID, folderID)
	foreignDeleted := domainmail.NewFolderReference(otherID, deletedID)
	activeDeleted := domainmail.NewFolderReference(accountID, deletedID)

	if err := r.DeleteFolder(context.Background(), accountID, foreign); !errors.Is(err, appshared.ErrAccountMismatch) {
		t.Fatalf("DeleteFolder(foreign folder) error = %v, want ErrAccountMismatch", err)
	}
	if _, err := r.EmptyFolderToDeletedItems(context.Background(), active, foreignDeleted); !errors.Is(err, appshared.ErrAccountMismatch) {
		t.Fatalf("EmptyFolderToDeletedItems(foreign Deleted Items) error = %v, want ErrAccountMismatch", err)
	}
	if _, err := r.EmptyFolderToDeletedItems(context.Background(), foreign, activeDeleted); !errors.Is(err, appshared.ErrAccountMismatch) {
		t.Fatalf("EmptyFolderToDeletedItems(foreign folder) error = %v, want ErrAccountMismatch", err)
	}
	for _, method := range []string{"DeleteFolder", "EmptyFolderToDeletedItems"} {
		if got := backend.MailProvider.Count(method); got != 0 {
			t.Fatalf("backend saw %d %s calls for a foreign account, want 0", got, method)
		}
	}
}
