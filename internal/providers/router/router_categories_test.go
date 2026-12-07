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

func TestRouter_CategoriesNeedTheirOwnCapabilityBeforeDispatch(t *testing.T) {
	t.Parallel()
	accountID := applicationtest.AccountID("cat-acct")
	folderID, _ := shared.NewFolderID("inbox")
	folder := domainmail.NewFolderReference(accountID, folderID)
	msgID := applicationtest.MessageID("m1")
	names := []domainmail.CategoryName{applicationtest.Must(domainmail.ParseCategoryName("Red"))}

	for name, tc := range map[string]struct {
		caps     domainaccount.MailCapabilities
		wantErr  error
		wantSent int
	}{
		"other write actions are not permission to categorize": {
			caps: domainaccount.NewMailCapabilities(
				domainaccount.MailActionSetReadState, domainaccount.MailActionMove, domainaccount.MailActionSetInferenceClassification,
			),
			wantErr: appshared.ErrUnsupportedOperation,
		},
		"read-only": {
			caps:    domainaccount.ReadOnlyMailCapabilities().Mail(),
			wantErr: appshared.ErrUnsupportedOperation,
		},
		"categories declared": {
			caps:     domainaccount.NewMailCapabilities(domainaccount.MailActionSetCategories),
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

			_, listErr := r.ListMasterCategories(context.Background(), accountID)
			_, setErr := r.SetMessageCategories(context.Background(), folder, msgID, names)

			for label, err := range map[string]error{"list": listErr, "set": setErr} {
				if !errors.Is(err, tc.wantErr) || (tc.wantErr == nil && err != nil) {
					t.Fatalf("%s error = %v, want %v", label, err, tc.wantErr)
				}
			}
			if got := backend.MailProvider.Count("ListMasterCategories"); got != tc.wantSent {
				t.Fatalf("backend saw %d catalog reads, want %d", got, tc.wantSent)
			}
			if got := backend.MailProvider.Count("SetMessageCategories"); got != tc.wantSent {
				t.Fatalf("backend saw %d category writes, want %d", got, tc.wantSent)
			}
		})
	}
}

func TestRouter_CategoriesRefuseWithoutAConnectedAccount(t *testing.T) {
	t.Parallel()
	accountID := applicationtest.AccountID("cat-acct")
	folderID, _ := shared.NewFolderID("inbox")
	backend := newFakeBackend(appaccount.ProviderMicrosoftGraph, accountID,
		domainaccount.NewCapabilities(domainaccount.NewMailCapabilities(domainaccount.MailActionSetCategories), domainaccount.ViewOnlyCalendarCapabilities()))
	r := router.NewAccountProviderRouter(backend, nil, true)

	if _, err := r.ListMasterCategories(context.Background(), accountID); err == nil {
		t.Fatal("a router with no active account read the catalog")
	}
	_, err := r.SetMessageCategories(context.Background(), domainmail.NewFolderReference(accountID, folderID), applicationtest.MessageID("m1"), nil)
	if err == nil {
		t.Fatal("a router with no active account dispatched a write")
	}
	if backend.MailProvider.Count("ListMasterCategories")+backend.MailProvider.Count("SetMessageCategories") != 0 {
		t.Fatal("the backend was reached without an active account")
	}
}
