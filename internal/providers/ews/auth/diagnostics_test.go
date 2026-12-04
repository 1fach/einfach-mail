package auth

import (
	"errors"
	"net/http"
	"testing"
)

func TestParseDiagnostics(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		header  http.Header
		wantErr error
		check   func(t *testing.T, d Diagnostics)
	}{
		{
			name: "password expired with https service url",
			header: http.Header{
				"X-Ms-Credential-Service-Credexpired": {"true"},
				"X-Ms-Credential-Service-Url":         {"https://passwords.example.test/change"},
			},
			wantErr: ErrPasswordExpired,
			check: func(t *testing.T, d Diagnostics) {
				var pe *PasswordExpiredError
				if !errors.As(d.Err(), &pe) || pe.ServiceURL != "https://passwords.example.test/change" {
					t.Fatalf("service url not surfaced: %+v", d)
				}
			},
		},
		{
			name: "non-https service url dropped",
			header: http.Header{
				"X-Ms-Credential-Service-Credexpired": {"TRUE"},
				"X-Ms-Credential-Service-Url":         {"http://passwords.example.test/"},
			},
			wantErr: ErrPasswordExpired,
			check: func(t *testing.T, d Diagnostics) {
				if d.ServiceURL != "" {
					t.Fatalf("insecure url kept: %q", d.ServiceURL)
				}
			},
		},
		{
			name:    "credentials expire soon",
			header:  http.Header{"X-Ms-Credentials-Expire": {"4"}},
			wantErr: ErrAuthFailed,
			check: func(t *testing.T, d Diagnostics) {
				if !d.HasExpiry || d.ExpiresInDays != 4 {
					t.Fatalf("expiry = %+v", d)
				}
			},
		},
		{
			name:    "x-ms-diagnostics invalid_grant",
			header:  http.Header{"X-Ms-Diagnostics": {`2000001;reason="grant; revoked";error_category="invalid_grant"`}},
			wantErr: ErrGrantRevoked,
			check: func(t *testing.T, d Diagnostics) {
				if d.Code != "2000001" || d.Reason != "grant; revoked" {
					t.Fatalf("diagnostics = %+v", d)
				}
			},
		},
		{
			name:    "bearer challenge error",
			header:  http.Header{"Www-Authenticate": {`Bearer error="invalid_grant"`}},
			wantErr: ErrGrantRevoked,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			d := ParseDiagnostics(tt.header)
			if err := d.Err(); !errors.Is(err, tt.wantErr) {
				t.Fatalf("Err() = %v, want %v", err, tt.wantErr)
			}
			if tt.check != nil {
				tt.check(t, d)
			}
		})
	}
}
