package config_test

import (
	"errors"
	"net/url"
	"slices"
	"testing"

	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/msgraph/config"
)

func TestParseCallbackPortEnv(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		value     string
		present   bool
		wantPort  uint16
		wantFixed bool
		wantErr   error
	}{
		{
			name:      "missing selects ephemeral",
			present:   false,
			wantPort:  0,
			wantFixed: false,
		},
		{
			name:      "zero selects ephemeral",
			value:     "0",
			present:   true,
			wantPort:  0,
			wantFixed: false,
		},
		{
			name:      "registered port",
			value:     "45879",
			present:   true,
			wantPort:  45879,
			wantFixed: true,
		},
		{
			name:      "max uint16 port",
			value:     "65535",
			present:   true,
			wantPort:  65535,
			wantFixed: true,
		},
		{
			name:    "empty string rejected",
			value:   "",
			present: true,
			wantErr: config.ErrInvalidCallbackPort,
		},
		{
			name:    "overflow rejected",
			value:   "65536",
			present: true,
			wantErr: config.ErrInvalidCallbackPort,
		},
		{
			name:    "negative rejected",
			value:   "-1",
			present: true,
			wantErr: config.ErrInvalidCallbackPort,
		},
		{
			name:    "whitespace rejected",
			value:   " 8080",
			present: true,
			wantErr: config.ErrInvalidCallbackPort,
		},
		{
			name:    "non-numeric rejected",
			value:   "abc",
			present: true,
			wantErr: config.ErrInvalidCallbackPort,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := config.ParseCallbackPortEnv(tt.value, tt.present)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("ParseCallbackPortEnv(%q, %v) err = %v, want %v", tt.value, tt.present, err, tt.wantErr)
			}
			if tt.wantErr != nil {
				return
			}
			if got.Number() != tt.wantPort || got.IsFixed() != tt.wantFixed {
				t.Fatalf("got port=%d fixed=%v, want port=%d fixed=%v", got.Number(), got.IsFixed(), tt.wantPort, tt.wantFixed)
			}
		})
	}
}

func TestParseRequiredCallbackPortEnv(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		value    string
		present  bool
		wantPort uint16
		wantErr  error
	}{
		{
			name:    "missing rejected",
			present: false,
			wantErr: config.ErrCallbackPortRequired,
		},
		{
			name:    "zero rejected",
			value:   "0",
			present: true,
			wantErr: config.ErrCallbackPortRequired,
		},
		{
			name:    "malformed rejected",
			value:   "not-a-port",
			present: true,
			wantErr: config.ErrInvalidCallbackPort,
		},
		{
			name:     "valid non-zero accepted",
			value:    "53123",
			present:  true,
			wantPort: 53123,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := config.ParseRequiredCallbackPortEnv(tt.value, tt.present)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if tt.wantErr == nil && got.Number() != tt.wantPort {
				t.Fatalf("port = %d, want %d", got.Number(), tt.wantPort)
			}
		})
	}
}

func TestValidateLoopbackRedirectURI(t *testing.T) {
	t.Parallel()

	fixedPort, err := config.FixedCallbackPort(1234)
	if err != nil {
		t.Fatalf("FixedCallbackPort: %v", err)
	}

	tests := []struct {
		name     string
		rawURI   string
		expected config.CallbackPort
		wantErr  bool
	}{
		{
			name:     "exact fixed port match",
			rawURI:   "http://127.0.0.1:1234/callback",
			expected: fixedPort,
		},
		{
			name:     "ephemeral allows any non-zero loopback port",
			rawURI:   "http://127.0.0.1:49152/callback",
			expected: config.EphemeralCallbackPort(),
		},
		{
			name:     "wrong fixed port rejected",
			rawURI:   "http://127.0.0.1:1235/callback",
			expected: fixedPort,
			wantErr:  true,
		},
		{
			name:     "localhost rejected",
			rawURI:   "http://localhost:1234/callback",
			expected: fixedPort,
			wantErr:  true,
		},
		{
			name:     "ipv6 loopback rejected",
			rawURI:   "http://[::1]:1234/callback",
			expected: fixedPort,
			wantErr:  true,
		},
		{
			name:     "https loopback rejected",
			rawURI:   "https://127.0.0.1:1234/callback",
			expected: fixedPort,
			wantErr:  true,
		},
		{
			name:     "port zero rejected",
			rawURI:   "http://127.0.0.1:0/callback",
			expected: config.EphemeralCallbackPort(),
			wantErr:  true,
		},
		{
			name:     "missing port rejected",
			rawURI:   "http://127.0.0.1/callback",
			expected: config.EphemeralCallbackPort(),
			wantErr:  true,
		},
		{
			name:     "wrong path rejected",
			rawURI:   "http://127.0.0.1:1234/other",
			expected: fixedPort,
			wantErr:  true,
		},
		{
			name:     "query string rejected",
			rawURI:   "http://127.0.0.1:1234/callback?foo=bar",
			expected: fixedPort,
			wantErr:  true,
		},
		{
			name:     "fragment rejected",
			rawURI:   "http://127.0.0.1:1234/callback#frag",
			expected: fixedPort,
			wantErr:  true,
		},
		{
			name:     "userinfo rejected",
			rawURI:   "http://user@127.0.0.1:1234/callback",
			expected: fixedPort,
			wantErr:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := config.ValidateLoopbackRedirectURI(tt.rawURI, tt.expected)
			if tt.wantErr && !errors.Is(err, config.ErrInvalidRedirectURI) {
				t.Fatalf("got err=%v, want ErrInvalidRedirectURI", err)
			}
			if !tt.wantErr && err != nil {
				t.Fatalf("unexpected err: %v", err)
			}
		})
	}
}

func TestPermissionScope_Scopes(t *testing.T) {
	t.Parallel()

	wantFull := []string{"Calendars.ReadWrite", "Contacts.Read", "Mail.ReadWrite", "Mail.Send", "MailboxSettings.Read", "User.Read", "offline_access"}
	tests := []struct {
		name  string
		scope config.PermissionScope
		want  []string
	}{
		{
			name:  "initial sign-in requests full mail and calendar scopes",
			scope: config.PermissionCurrent,
			want:  wantFull,
		},
		{
			name:  "mail read-write requests full scopes",
			scope: config.PermissionMailReadWrite,
			want:  wantFull,
		},
		{
			name:  "calendar read-write requests full scopes",
			scope: config.PermissionCalendarReadWrite,
			want:  wantFull,
		},
		{
			name:  "send mail requests full scopes",
			scope: config.PermissionSendMail,
			want:  wantFull,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := tt.scope.Scopes()
			if !slices.Equal(got, tt.want) {
				t.Fatalf("Scopes() = %v, want %v", got, tt.want)
			}
			// Mutating returned slice must not affect subsequent calls.
			got[0] = "tampered"
			if !slices.Equal(tt.scope.Scopes(), tt.want) {
				t.Fatalf("Scopes() mutated backing slice")
			}
		})
	}

	if config.PermissionScope(99).Valid() || config.PermissionScope(99).Scopes() != nil {
		t.Fatalf("invalid permission scope must not be valid")
	}
}

func TestClientConfigValidation(t *testing.T) {
	t.Parallel()

	clientID, err := shared.ParseUUID("00000000-0000-0000-0000-000000000001")
	if err != nil {
		t.Fatalf("ParseUUID: %v", err)
	}
	fixedPort, err := config.FixedCallbackPort(8400)
	if err != nil {
		t.Fatalf("FixedCallbackPort: %v", err)
	}
	msEndpoints := config.MicrosoftEndpoints()

	if _, err := config.NewDesktopClientConfig(clientID, config.EphemeralCallbackPort(), msEndpoints); !errors.Is(err, config.ErrCallbackPortRequired) {
		t.Fatalf("expected ErrCallbackPortRequired for ephemeral desktop port, got %v", err)
	}
	if _, err := config.NewDesktopClientConfig(shared.UUID{}, fixedPort, msEndpoints); !errors.Is(err, config.ErrInvalidClientID) {
		t.Fatalf("expected ErrInvalidClientID for zero UUID, got %v", err)
	}

	if msEndpoints.Authorization.String() != config.DefaultAuthorizationEndpoint || msEndpoints.Authorization.Path != "/common/oauth2/v2.0/authorize" {
		t.Fatalf("unexpected default Authorization endpoint: %q", msEndpoints.Authorization.String())
	}
	if msEndpoints.Token.String() != config.DefaultTokenEndpoint || msEndpoints.Token.Path != "/common/oauth2/v2.0/token" {
		t.Fatalf("unexpected default Token endpoint: %q", msEndpoints.Token.String())
	}

	cfg, err := config.NewDesktopClientConfig(clientID, fixedPort, msEndpoints)
	if err != nil {
		t.Fatalf("NewDesktopClientConfig: %v", err)
	}
	if cfg.CallbackPort.RedirectURI() != "http://127.0.0.1:8400/callback" {
		t.Fatalf("unexpected RedirectURI: %q", cfg.CallbackPort.RedirectURI())
	}

	httpMe, _ := url.Parse("http://graph.microsoft.com/v1.0/me")
	badEndpoints := msEndpoints.Clone()
	badEndpoints.GraphMe = httpMe
	if _, err := config.NewClientConfig(clientID, fixedPort, badEndpoints); !errors.Is(err, config.ErrInvalidEndpoint) {
		t.Fatalf("expected ErrInvalidEndpoint for http graph endpoint, got %v", err)
	}
}

func TestLegacyScopesAreTheFiveScopesBeforeMailboxSettings(t *testing.T) {
	t.Parallel()

	want := []string{"Calendars.ReadWrite", "Mail.ReadWrite", "Mail.Send", "User.Read", "offline_access"}
	got := config.LegacyScopes()
	if !slices.Equal(got, want) {
		t.Fatalf("LegacyScopes() = %v, want %v", got, want)
	}
	got[0] = "mutated"
	if again := config.LegacyScopes(); !slices.Equal(again, want) {
		t.Fatalf("LegacyScopes() = %v after a caller mutated a copy, want a fresh slice", again)
	}
	if slices.Contains(want, "MailboxSettings.Read") {
		t.Fatal("legacy scopes must not include MailboxSettings.Read")
	}
	if !slices.Contains(config.PermissionCurrent.Scopes(), "MailboxSettings.Read") {
		t.Fatal("the current scopes must include MailboxSettings.Read")
	}
}

func TestFallbackScopeSetsDropContactsReadThenMailboxSettingsRead(t *testing.T) {
	t.Parallel()

	want := [][]string{
		{"Calendars.ReadWrite", "Mail.ReadWrite", "Mail.Send", "MailboxSettings.Read", "User.Read", "offline_access"},
		{"Calendars.ReadWrite", "Mail.ReadWrite", "Mail.Send", "User.Read", "offline_access"},
	}
	got := config.FallbackScopeSets()
	if len(got) != len(want) {
		t.Fatalf("FallbackScopeSets() = %v, want %d sets", got, len(want))
	}
	for i := range want {
		if !slices.Equal(got[i], want[i]) {
			t.Fatalf("FallbackScopeSets()[%d] = %v, want %v", i, got[i], want[i])
		}
	}
	got[0][0] = "mutated"
	got[1][0] = "mutated"
	again := config.FallbackScopeSets()
	if !slices.Equal(again[0], want[0]) || !slices.Equal(again[1], want[1]) {
		t.Fatalf("FallbackScopeSets() = %v after a caller mutated a copy, want fresh slices", again)
	}
	if slices.Contains(want[0], "Contacts.Read") || slices.Contains(want[1], "Contacts.Read") {
		t.Fatal("no fallback set may include Contacts.Read")
	}
	if !slices.Contains(config.PermissionCurrent.Scopes(), "Contacts.Read") {
		t.Fatal("the current scopes must include Contacts.Read")
	}
}
