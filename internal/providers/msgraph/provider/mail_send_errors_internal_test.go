package provider

import (
	"errors"
	"fmt"
	"testing"

	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	"einfach-mail/internal/providers/msgraph/auth"
	"einfach-mail/internal/providers/msgraph/transport"
)

// A token that cannot be had because the user or tenant denied consent is a missing
// permission, and no other token failure is.
func TestMapSendAccessTokenErrorMeansAMissingPermissionOnlyForDeniedConsent(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		err  error
		want error
	}{
		"consent denied":   {auth.ErrAccessDenied, appmail.ErrSendPermissionRequired},
		"consent wrapped":  {fmt.Errorf("refresh: %w", auth.ErrAccessDenied), appmail.ErrSendPermissionRequired},
		"sign-in expired":  {auth.ErrSignInExpired, appshared.ErrSignInRequired},
		"service down":     {auth.ErrServiceUnavailable, appshared.ErrServiceUnavailable},
		"account mismatch": {auth.ErrAccountMismatch, appshared.ErrAccountMismatch},
	} {
		if got := mapSendAccessTokenError(tc.err); !errors.Is(got, tc.want) {
			t.Errorf("%s: error = %v, want %v", name, got, tc.want)
		}
	}
}

func TestMapSendGraphErrorKeepsEachRefusalApart(t *testing.T) {
	t.Parallel()
	refusals := []struct {
		name string
		in   error
		want error
	}{
		{"missing permission", transport.ErrAccessDenied, appmail.ErrSendPermissionRequired},
		{"blocked account", transport.ErrSendBlocked, appmail.ErrSendBlocked},
		{"full mailbox", transport.ErrMailboxFull, appmail.ErrMailboxFull},
		{"unknown refusal", transport.ErrSendRefused, appmail.ErrSendRefused},
		{"refused sender", transport.ErrSenderRejected, appmail.ErrSenderRejected},
	}
	for _, tc := range refusals {
		got := mapSendGraphError(fmt.Errorf("send: %w", tc.in))
		for _, other := range refusals {
			if want := other.want == tc.want; errors.Is(got, other.want) != want {
				t.Errorf("%s: error = %v, is %v = %v, want %v", tc.name, got, other.want, errors.Is(got, other.want), want)
			}
		}
		if errors.Is(got, appshared.ErrAccessDenied) {
			t.Errorf("%s: error = %v reads as a read denial", tc.name, got)
		}
	}
}
