package provider_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"

	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
)

func TestProvider_DeclaresReadingContacts(t *testing.T) {
	t.Parallel()
	p, accountID := connectWithMux(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotFound) }, nil)
	caps, err := p.MailCapabilities(context.Background(), accountID)
	if err != nil || !caps.Supports(domainaccount.MailActionReadContacts) {
		t.Fatalf("MailCapabilities() = %v, %v; want ReadContacts supported", caps, err)
	}
}

func TestProvider_ListContactsReadsTheV1Contacts(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var requests []string
	p, accountID := connectWithMux(t, func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/me/contacts") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		mu.Lock()
		requests = append(requests, r.Method+" "+r.URL.EscapedPath()+"?"+r.URL.RawQuery)
		mu.Unlock()
		_, _ = w.Write([]byte(`{"value":[{"id":"c1","displayName":"Claire Example","emailAddresses":[{"address":"claire@example.test"}]}]}`))
	}, nil)

	got, err := p.ListContacts(context.Background(), accountID)
	if err != nil || len(got) != 1 || got[0].DisplayName() != "Claire Example" {
		t.Fatalf("ListContacts = (%v, %v)", got, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(requests) != 1 || requests[0] != "GET /v1.0/me/contacts?$select=id,displayName,emailAddresses&$top=100" {
		t.Fatalf("requests = %v, want one GET on the v1.0 endpoint selecting only the suggestion fields", requests)
	}
}

func TestProvider_ListContactsMapsDenialAndSignIn(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		status int
		want   error
	}{
		"403 access denied": {http.StatusForbidden, appshared.ErrAccessDenied},
		"401 sign in":       {http.StatusUnauthorized, appshared.ErrSignInRequired},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p, accountID := connectWithMux(t, func(w http.ResponseWriter, r *http.Request) {
				if !strings.HasSuffix(r.URL.Path, "/me/contacts") {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(`{"error":{"message":"private-name"}}`))
			}, nil)
			_, err := p.ListContacts(context.Background(), accountID)
			if !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
			if err != nil && strings.Contains(err.Error(), "private") {
				t.Fatalf("error %q leaks the response body", err)
			}
		})
	}
}
