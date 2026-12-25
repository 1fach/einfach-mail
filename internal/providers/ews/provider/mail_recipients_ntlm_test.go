package provider_test

import (
	"context"
	"sync/atomic"
	"testing"

	appaccount "einfach-mail/internal/application/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

// A request that starts on an ended context can still reach the pinned NTLM
// transport and close the authenticated connection it picked. So once the
// lookup window has ended, no lookup may start at all. Each handshake counted
// after the opens below is a connection that was lost and made again.
func TestFetchMessageContentStartsNoLookupAfterTheWindowEndedAndKeepsNTLMConnections(t *testing.T) {
	t.Parallel()
	var withLegacy, windowEnded atomic.Bool
	f := &contentFixture{}
	base := defaultBootstrapHandler(&f.srv)
	f.srv = newSyntheticEWS(t, profile2013SP1, true, func(action, reqVersion, body string) (int, string) {
		switch action {
		case "GetItem":
			if withLegacy.Load() {
				return mimeItem(f.srv, "Message", recipientsXML([]string{exMailbox(0), exMailbox(1), exMailbox(2), exMailbox(3), exMailbox(4)}, nil, nil))
			}
			return mimeItem(f.srv, "Message", "")
		case "ResolveNames":
			return perItemError(f.srv, "ErrorNameResolutionNoResults")
		}
		return base(action, reqVersion, body)
	})
	prov, _, _, accountID := connectSyntheticProvider(t, f.srv, appaccount.EwsAuthNTLM)
	prov.EndRecipientLookupsWith(func(parent context.Context) (context.Context, context.CancelFunc) {
		ctx, cancel := context.WithCancel(parent)
		if windowEnded.Load() {
			cancel()
		}
		return ctx, cancel
	})
	folderID, _ := domainshared.NewFolderID("inbox-id")
	f.prov, f.folder = prov, domainmail.NewFolderReference(accountID, folderID)

	openMany := func(count int) {
		t.Helper()
		for range count {
			if _, err := f.open(t); err != nil {
				t.Fatalf("open: %v", err)
			}
		}
	}
	openMany(8) // warms every lane
	lost := int64(0)
	for range 10 {
		withLegacy.Store(true)
		windowEnded.Store(true)
		openMany(1)
		withLegacy.Store(false)
		windowEnded.Store(false)
		before := f.srv.ntlm.Handshakes.Load()
		openMany(8)
		lost += f.srv.ntlm.Handshakes.Load() - before
	}
	if got := len(f.requests("ResolveNames")); got != 0 {
		t.Errorf("ResolveNames calls = %d, want none after the window ended", got)
	}
	if lost != 0 {
		t.Errorf("%d authenticated connections were lost and made again, want 0", lost)
	}
}
