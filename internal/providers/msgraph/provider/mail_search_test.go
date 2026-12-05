package provider_test

import (
	"errors"
	"net/http"
	"sync/atomic"
	"testing"

	"context"

	"einfach-mail/internal/application/applicationtest"
	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
)

// Server search is built in a later change. Until then Graph declares no
// capability for it and never sends a request.
func TestGraphDoesNotSearchTheServerYet(t *testing.T) {
	t.Parallel()
	var requests atomic.Int32
	_, p := newTestProvider(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { requests.Add(1) }), testProviderOpts{})
	accountID := applicationtest.AccountID("graph-search")
	query := applicationtest.Must(domainmail.ParseSearchQuery("synthetic"))

	caps, err := p.MailCapabilities(context.Background(), accountID)
	if err != nil || caps.Supports(domainaccount.MailActionSearchServer) {
		t.Fatalf("MailCapabilities = %v, %v, want no server search", caps, err)
	}
	_, err = p.SearchMessages(context.Background(), applicationtest.FolderRef(accountID, "inbox"), query, shared.None[appmail.SearchCursor]())
	if !errors.Is(err, appshared.ErrUnsupportedOperation) {
		t.Fatalf("SearchMessages error = %v, want ErrUnsupportedOperation", err)
	}
	if n := requests.Load(); n != 0 {
		t.Fatalf("Graph search sent %d requests, want none", n)
	}
}
