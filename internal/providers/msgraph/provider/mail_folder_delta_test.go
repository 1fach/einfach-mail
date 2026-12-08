package provider_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/msgraph/provider"
)

func TestProvider_FolderDeltaMapsRoundsAndErrors(t *testing.T) {
	t.Parallel()

	var status atomic.Int32
	status.Store(http.StatusOK)
	var body atomic.Value
	body.Store(`{"value":[]}`)
	var resumed atomic.Bool
	p, accountID := connectWithMux(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method != http.MethodGet || r.URL.Path != "/v1.0/me/mailFolders/delta" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.URL.Query().Get("$deltatoken") != "" {
			resumed.Store(true)
		}
		if st := int(status.Load()); st != http.StatusOK {
			w.WriteHeader(st)
			_, _ = w.Write([]byte(`{"error":{"code":"syncStateNotFound","message":"m"}}`))
			return
		}
		_, _ = w.Write([]byte(strings.ReplaceAll(body.Load().(string), "HOST", r.Host)))
	}, nil)

	t.Run("an initial round", func(t *testing.T) {
		body.Store(`{"value":[{"id":"f1","displayName":"One","parentFolderId":"root","unreadItemCount":2}],` +
			`"@odata.deltaLink":"https://HOST/v1.0/me/mailFolders/delta?$deltatoken=t1"}`)
		round, err := p.FolderDelta(context.Background(), accountID, shared.None[domainmail.FolderDeltaCursor]())
		if err != nil || !round.IsInitial() || len(round.Changes()) != 1 {
			t.Fatalf("FolderDelta = (%v, %v)", round, err)
		}
	})

	t.Run("a continuation from the saved cursor", func(t *testing.T) {
		root, _ := shared.NewFolderID("root")
		link := round1Link(t, p, accountID)
		cursor := domainmail.NewFolderDeltaCursor(link, root)
		body.Store(`{"value":[],"@odata.deltaLink":"https://HOST/v1.0/me/mailFolders/delta?$deltatoken=t2"}`)
		round, err := p.FolderDelta(context.Background(), accountID, shared.Some(cursor))
		if err != nil || round.IsInitial() || !resumed.Load() {
			t.Fatalf("FolderDelta = (%v, %v), resumed %v", round, err, resumed.Load())
		}
	})

	t.Run("a rejected cursor", func(t *testing.T) {
		root, _ := shared.NewFolderID("root")
		link := round1Link(t, p, accountID)
		status.Store(http.StatusGone)
		defer status.Store(http.StatusOK)
		_, err := p.FolderDelta(context.Background(), accountID, shared.Some(domainmail.NewFolderDeltaCursor(link, root)))
		if !errors.Is(err, appshared.ErrDeltaCursorRejected) {
			t.Fatalf("error = %v, want ErrDeltaCursorRejected", err)
		}
	})

	t.Run("a response that breaks the contract", func(t *testing.T) {
		body.Store(`{"value":[]}`)
		_, err := p.FolderDelta(context.Background(), accountID, shared.None[domainmail.FolderDeltaCursor]())
		if !errors.Is(err, appshared.ErrInvalidResponse) {
			t.Fatalf("error = %v, want ErrInvalidResponse", err)
		}
	})
}

// round1Link returns a saved delta link that the provider's authority accepts.
func round1Link(t *testing.T, p *provider.Provider, accountID shared.AccountID) domainmail.DeltaLink {
	t.Helper()
	round, err := p.FolderDelta(context.Background(), accountID, shared.None[domainmail.FolderDeltaCursor]())
	if err != nil {
		t.Fatalf("FolderDelta: %v", err)
	}
	return round.NextLink()
}

func TestProvider_FolderUnreadCountMapsErrors(t *testing.T) {
	t.Parallel()

	var status atomic.Int32
	status.Store(http.StatusOK)
	p, accountID := connectWithMux(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/v1.0/me/mailFolders/f1" || r.URL.RawQuery != "$select=unreadItemCount" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if st := int(status.Load()); st != http.StatusOK {
			w.WriteHeader(st)
			return
		}
		_, _ = w.Write([]byte(`{"id":"f1","unreadItemCount":5}`))
	}, nil)
	id, _ := shared.NewFolderID("f1")
	folder := domainmail.NewFolderReference(accountID, id)

	if unread, err := p.FolderUnreadCount(context.Background(), folder); err != nil {
		t.Fatalf("FolderUnreadCount: %v", err)
	} else if count, ok := unread.Get(); !ok || count != 5 {
		t.Fatalf("unread = (%v, %v), want 5", count, ok)
	}

	for _, tc := range []struct {
		status int
		want   error
	}{
		{http.StatusNotFound, appmail.ErrFolderNotFound},
		{http.StatusForbidden, appshared.ErrAccessDenied},
		{http.StatusUnauthorized, appshared.ErrSignInRequired},
		{http.StatusServiceUnavailable, appshared.ErrServiceUnavailable},
	} {
		status.Store(int32(tc.status))
		if _, err := p.FolderUnreadCount(context.Background(), folder); !errors.Is(err, tc.want) {
			t.Fatalf("status %d error = %v, want %v", tc.status, err, tc.want)
		}
	}
}

func TestProvider_FolderDelta401InvalidatesTheTokenSoTheNextCallRefreshes(t *testing.T) {
	t.Parallel()

	var tokenCalls, deltaStatus atomic.Int32
	deltaStatus.Store(http.StatusUnauthorized)
	_, p := newTestProvider(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/organizations/oauth2/v2.0/token":
			n := tokenCalls.Add(1)
			_, _ = w.Write([]byte(`{"token_type":"Bearer","expires_in":3600,"access_token":"access-` + string(rune('0'+n)) + `","refresh_token":"refresh-1"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1.0/me":
			_, _ = w.Write([]byte(`{"id":"account-delta","displayName":"Delta User"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1.0/me/mailFolders/delta":
			if st := int(deltaStatus.Load()); st != http.StatusOK {
				w.WriteHeader(st)
				return
			}
			_, _ = w.Write([]byte(`{"value":[],"@odata.deltaLink":"https://` + r.Host + `/v1.0/me/mailFolders/delta?$deltatoken=t"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}), testProviderOpts{browser: completeCallbackBrowser("code-delta", nil)})
	accountID := connectTestAccount(t, p).Profile.ID()

	if _, err := p.FolderDelta(context.Background(), accountID, shared.None[domainmail.FolderDeltaCursor]()); !errors.Is(err, appshared.ErrSignInRequired) {
		t.Fatalf("401 FolderDelta error = %v, want ErrSignInRequired", err)
	}
	deltaStatus.Store(http.StatusOK)
	if _, err := p.FolderDelta(context.Background(), accountID, shared.None[domainmail.FolderDeltaCursor]()); err != nil {
		t.Fatalf("FolderDelta after the 401: %v", err)
	}
	if tokenCalls.Load() != 2 {
		t.Fatalf("token requests = %d, want 1 refresh after the 401", tokenCalls.Load())
	}
}
