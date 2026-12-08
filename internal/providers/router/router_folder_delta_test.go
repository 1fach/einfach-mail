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

func TestRouter_FolderDeltaAndUnreadDelegateOnlyForTheActiveAccount(t *testing.T) {
	t.Parallel()
	accountID := applicationtest.AccountID("delta-acct")
	other := applicationtest.AccountID("other-acct")
	folder := applicationtest.FolderRef(accountID, "inbox")
	foreign := applicationtest.FolderRef(other, "inbox")
	none := shared.None[domainmail.FolderDeltaCursor]()

	backend := newFakeBackend(appaccount.ProviderMicrosoftGraph, accountID, domainaccount.NewCapabilities(domainaccount.FullMailCapabilities(), domainaccount.ViewOnlyCalendarCapabilities()))
	round := domainmail.NewFolderDeltaRound(nil, domainmail.NewDeltaLink("link"), true)
	var continuation shared.Option[domainmail.FolderDeltaCursor]
	backend.MailProvider.FolderDeltaFn = func(c shared.Option[domainmail.FolderDeltaCursor]) (domainmail.FolderDeltaRound, error) {
		continuation = c
		return round, nil
	}
	var askedAbout domainmail.FolderReference
	backend.MailProvider.FolderUnreadFn = func(asked domainmail.FolderReference) (shared.Option[domainmail.UnreadCount], error) {
		askedAbout = asked
		return shared.Some(domainmail.UnreadCount(4)), nil
	}
	r := router.NewAccountProviderRouter(backend, nil, true)

	if _, err := r.FolderDelta(context.Background(), accountID, none); !errors.Is(err, appshared.ErrSignInRequired) {
		t.Fatalf("FolderDelta while unconnected = %v, want ErrSignInRequired", err)
	}
	if _, err := r.FolderUnreadCount(context.Background(), folder); !errors.Is(err, appshared.ErrSignInRequired) {
		t.Fatalf("FolderUnreadCount while unconnected = %v, want ErrSignInRequired", err)
	}
	if _, err := r.ConnectAccount(context.Background(), appaccount.Microsoft365ConnectionRequest(), nil); err != nil {
		t.Fatalf("ConnectAccount: %v", err)
	}

	root, _ := shared.NewFolderID("root")
	saved := shared.Some(domainmail.NewFolderDeltaCursor(domainmail.NewDeltaLink("saved"), root))
	got, err := r.FolderDelta(context.Background(), accountID, saved)
	if err != nil || got.NextLink().Value() != "link" || !got.IsInitial() {
		t.Fatalf("FolderDelta = (%v, %v)", got, err)
	}
	if cursor, ok := continuation.Get(); !ok || cursor.DeltaLink().Value() != "saved" {
		t.Fatalf("the backend saw continuation %v, want the saved cursor", continuation)
	}
	unread, err := r.FolderUnreadCount(context.Background(), folder)
	if count, ok := unread.Get(); err != nil || !ok || count != 4 || askedAbout != folder {
		t.Fatalf("FolderUnreadCount = (%v, %v), backend asked about %v", unread, err, askedAbout)
	}

	if _, err := r.FolderDelta(context.Background(), other, none); !errors.Is(err, appshared.ErrAccountMismatch) {
		t.Fatalf("FolderDelta(other account) = %v, want ErrAccountMismatch", err)
	}
	if _, err := r.FolderUnreadCount(context.Background(), foreign); !errors.Is(err, appshared.ErrAccountMismatch) {
		t.Fatalf("FolderUnreadCount(other account) = %v, want ErrAccountMismatch", err)
	}
	if backend.MailProvider.Count("FolderDelta") != 1 || backend.MailProvider.Count("FolderUnreadCount") != 1 {
		t.Fatalf("backend saw %d deltas and %d unread reads, want one each", backend.MailProvider.Count("FolderDelta"), backend.MailProvider.Count("FolderUnreadCount"))
	}
}
