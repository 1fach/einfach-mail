package provider_test

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
	"testing"

	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/msgraph/provider"
)

// connectWithProfile connects an account whose /me response is profile, and
// routes every other request to handler.
func connectWithProfile(t *testing.T, profile *atomic.Value, handler http.HandlerFunc) (*provider.Provider, shared.AccountID) {
	t.Helper()
	_, p := newTestProvider(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/organizations/oauth2/v2.0/token":
			_, _ = w.Write([]byte(`{"token_type":"Bearer","expires_in":3600,"access_token":"access-1","refresh_token":"refresh-1"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1.0/me":
			_, _ = w.Write([]byte(profile.Load().(string)))
		default:
			handler(w, r)
		}
	}), testProviderOpts{browser: completeCallbackBrowser("code-mail", nil)})
	acc := connectTestAccount(t, p)
	return p, acc.Profile.ID()
}

const aliasProfile = `{"id":"account-mail","displayName":"Mail User","mail":"ada@example.test",` +
	`"proxyAddresses":["SMTP:ada@example.test","smtp:billing@example.test","SIP:ada@example.test"]}`

func TestProvider_VerifiedSendersReadsTheLiveProfile(t *testing.T) {
	t.Parallel()
	var profile atomic.Value
	profile.Store(aliasProfile)
	p, accountID := connectWithProfile(t, &profile, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNotFound) })

	senders, err := p.VerifiedSenders(context.Background(), accountID)
	if err != nil || len(senders) != 2 || senders[0].Value() != "ada@example.test" || senders[1].Value() != "billing@example.test" {
		t.Fatalf("VerifiedSenders() = %d senders, %v", len(senders), err)
	}

	// An alias the tenant removed after sign-in stops being verified.
	profile.Store(`{"id":"account-mail","mail":"ada@example.test","proxyAddresses":["SMTP:ada@example.test"]}`)
	senders, err = p.VerifiedSenders(context.Background(), accountID)
	if err != nil || len(senders) != 1 {
		t.Fatalf("VerifiedSenders() after removal = %d senders, %v", len(senders), err)
	}
}

func TestProvider_VerifiedSendersRefusesAProfileOfAnotherAccount(t *testing.T) {
	t.Parallel()
	var profile atomic.Value
	profile.Store(aliasProfile)
	p, accountID := connectWithProfile(t, &profile, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNotFound) })
	profile.Store(`{"id":"another-account","mail":"eve@example.test","proxyAddresses":["smtp:eve-alias@example.test"]}`)
	if senders, err := p.VerifiedSenders(context.Background(), accountID); err == nil || len(senders) != 0 {
		t.Fatalf("VerifiedSenders = %d senders, %v; want another account's addresses refused", len(senders), err)
	}
}

func TestProvider_VerifiedSendersRefusesAnotherAccount(t *testing.T) {
	t.Parallel()
	var profile atomic.Value
	profile.Store(aliasProfile)
	p, _ := connectWithProfile(t, &profile, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNotFound) })
	other, _ := shared.NewAccountID("another-account")
	if _, err := p.VerifiedSenders(context.Background(), other); err == nil {
		t.Fatal("VerifiedSenders for an account that is not connected succeeded")
	}
}

func TestProvider_RefusedSenderIsDistinctFromMissingPermission(t *testing.T) {
	t.Parallel()
	var profile atomic.Value
	profile.Store(aliasProfile)
	var status atomic.Int32
	var code atomic.Value
	var writes atomic.Int32
	p, accountID := connectWithProfile(t, &profile, func(w http.ResponseWriter, r *http.Request) {
		writes.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(int(status.Load()))
		if c, _ := code.Load().(string); c != "" {
			_, _ = w.Write([]byte(`{"error":{"code":"` + c + `","message":"synthetic"}}`))
		}
	})
	to, _ := domainmail.ParseRecipient("bob@example.test")
	subject, _ := domainmail.ParseSubject("Hello")
	draft := domainmail.NewDraft(to, subject, "body")
	draftID, _ := shared.NewMessageID("draft-1")

	tests := []struct {
		name   string
		status int
		code   string
		want   error
	}{
		{"send as denied", http.StatusForbidden, "ErrorSendAsDenied", appmail.ErrSenderRejected},
		{"invalid sender", http.StatusBadRequest, "ErrorInvalidSender", appmail.ErrSenderRejected},
		{"missing permission", http.StatusForbidden, "ErrorAccessDenied", appmail.ErrSendPermissionRequired},
		{"blocked account", http.StatusForbidden, "ErrorAccountSuspend", appmail.ErrSendBlocked},
		{"unknown refusal", http.StatusForbidden, "", appmail.ErrSendRefused},
		{"other rejection", http.StatusBadRequest, "ErrorInvalidRecipients", appmail.ErrSendRejected},
		{"timeout", http.StatusRequestTimeout, "ErrorSendAsDenied", appmail.ErrSendOutcomeUnknown},
	}
	for _, tc := range tests {
		status.Store(int32(tc.status))
		code.Store(tc.code)
		calls := map[string]func() error{
			"SendMail":  func() error { return p.SendMail(context.Background(), accountID, draft) },
			"SendDraft": func() error { return p.SendDraft(context.Background(), accountID, draftID) },
		}
		for name, call := range calls {
			before := writes.Load()
			err := call()
			if !errors.Is(err, tc.want) {
				t.Errorf("%s %s error = %v, want %v", tc.name, name, err, tc.want)
			}
			if tc.want == appmail.ErrSenderRejected && (errors.Is(err, appmail.ErrSendPermissionRequired) || errors.Is(err, appshared.ErrSignInRequired)) {
				t.Errorf("%s %s reported a permission problem", tc.name, name)
			}
			if writes.Load()-before != 1 {
				t.Errorf("%s %s made %d requests, want exactly 1", tc.name, name, writes.Load()-before)
			}
		}
	}
}
