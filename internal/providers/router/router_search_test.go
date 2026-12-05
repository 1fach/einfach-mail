package router_test

import (
	"context"
	"errors"
	"testing"

	appaccount "einfach-mail/internal/application/account"
	"einfach-mail/internal/application/applicationtest"
	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/router"
)

func TestRouterSearchMessagesIsGatedByTheServerSearchCapability(t *testing.T) {
	t.Parallel()
	accountID := applicationtest.AccountID("search-acct")
	folder := applicationtest.FolderRef(accountID, "inbox")
	query := applicationtest.Must(domainmail.ParseSearchQuery("synthetic"))
	none := shared.None[appmail.SearchCursor]()

	connect := func(t *testing.T, mail domainaccount.MailCapabilities) (*router.AccountProviderRouter, *fakeBackend) {
		t.Helper()
		caps := domainaccount.NewCapabilities(mail, domainaccount.ViewOnlyCalendarCapabilities())
		backend := newFakeBackend(appaccount.ProviderMicrosoftGraph, accountID, caps)
		r := router.NewAccountProviderRouter(backend, nil, true)
		if _, err := r.ConnectAccount(context.Background(), appaccount.Microsoft365ConnectionRequest(), nil); err != nil {
			t.Fatalf("ConnectAccount: %v", err)
		}
		return r, backend
	}

	t.Run("without the capability the backend is never called", func(t *testing.T) {
		t.Parallel()
		r, backend := connect(t, domainaccount.FullMailCapabilities())
		_, err := r.SearchMessages(context.Background(), folder, query, none)
		if !errors.Is(err, appshared.ErrUnsupportedOperation) {
			t.Fatalf("SearchMessages error = %v, want ErrUnsupportedOperation", err)
		}
		if n := backend.MailProvider.Count("SearchMessages"); n != 0 {
			t.Fatalf("the backend saw %d searches, want none", n)
		}
	})

	t.Run("with the capability it delegates", func(t *testing.T) {
		t.Parallel()
		r, backend := connect(t, domainaccount.NewMailCapabilities(domainaccount.MailActionSearchServer))
		want := appmail.SearchPage{Next: shared.Some(appmail.NewSearchCursor("next"))}
		backend.MailProvider.SearchFn = func(context.Context, domainmail.FolderReference, domainmail.SearchQuery, shared.Option[appmail.SearchCursor]) (appmail.SearchPage, error) {
			return want, nil
		}
		page, err := r.SearchMessages(context.Background(), folder, query, none)
		if err != nil {
			t.Fatalf("SearchMessages error = %v", err)
		}
		if next, ok := page.Next.Get(); !ok || next.Value() != "next" {
			t.Fatalf("page = %+v, want the backend's page", page)
		}
	})

	t.Run("a foreign account is refused", func(t *testing.T) {
		t.Parallel()
		r, _ := connect(t, domainaccount.NewMailCapabilities(domainaccount.MailActionSearchServer))
		other := applicationtest.FolderRef(applicationtest.AccountID("someone-else"), "inbox")
		if _, err := r.SearchMessages(context.Background(), other, query, none); !errors.Is(err, appshared.ErrAccountMismatch) {
			t.Fatalf("SearchMessages(foreign) error = %v, want ErrAccountMismatch", err)
		}
	})
}
