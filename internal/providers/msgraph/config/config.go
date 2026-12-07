// Package config defines Microsoft Entra and Graph v1.0 client configuration,
// loopback callback port rules, and delegated permission scope sets.
package config

import (
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"einfach-mail/internal/domain/shared"
)

const (
	// CallbackHost is the IPv4 loopback literal required for Entra desktop redirects.
	CallbackHost = "127.0.0.1"
	// CallbackPath is the fixed callback path registered for Entra desktop redirects.
	CallbackPath = "/callback"

	// DefaultAuthorizationEndpoint is the Microsoft Entra common v2.0 authorization URL for Microsoft 365 and personal Microsoft accounts.
	DefaultAuthorizationEndpoint = "https://login.microsoftonline.com/common/oauth2/v2.0/authorize"
	// DefaultTokenEndpoint is the Microsoft Entra common v2.0 token URL for Microsoft 365 and personal Microsoft accounts.
	DefaultTokenEndpoint = "https://login.microsoftonline.com/common/oauth2/v2.0/token"
	// DefaultGraphMeEndpoint is the Microsoft Graph v1.0 profile endpoint.
	DefaultGraphMeEndpoint = "https://graph.microsoft.com/v1.0/me?$select=id,displayName,mail,userPrincipalName,proxyAddresses"
	// DefaultGraphBaseURL is the Microsoft Graph v1.0 API root URL.
	DefaultGraphBaseURL = "https://graph.microsoft.com/v1.0/"

	// DefaultCredentialAccountKey is the SecretStore key for the Microsoft 365 refresh record.
	DefaultCredentialAccountKey = "microsoft-365-refresh-token"

	// EnvEntraClientID is the environment variable naming the Entra application client UUID.
	EnvEntraClientID = "EINFACH_MAIL_ENTRA_CLIENT_ID"
	// EnvEntraCallbackPort is the environment variable naming the registered loopback port.
	EnvEntraCallbackPort = "EINFACH_MAIL_ENTRA_CALLBACK_PORT"
)

var (
	// ErrInvalidCallbackPort reports a callback port outside 0..65535 or non-numeric input.
	ErrInvalidCallbackPort = errors.New("callback port must be an integer from 0 through 65535")
	// ErrCallbackPortRequired reports a missing or zero registered loopback port.
	ErrCallbackPortRequired = errors.New("registered loopback callback port must be non-zero")
	// ErrInvalidRedirectURI reports a redirect URI that violates IPv4 loopback callback rules.
	ErrInvalidRedirectURI = errors.New("redirect URI must use http://127.0.0.1:<port>/callback")
	// ErrInvalidClientID reports a zero or malformed Entra client UUID.
	ErrInvalidClientID = errors.New("entra client ID must be a non-zero UUID")
	// ErrInvalidEndpoint reports a missing, non-HTTPS, or malformed Entra/Graph endpoint URL.
	ErrInvalidEndpoint = errors.New("invalid Microsoft Entra or Graph endpoint URL")
	// ErrInvalidPermissionScope reports an unknown delegated permission scope request.
	ErrInvalidPermissionScope = errors.New("invalid Graph delegated permission scope request")
)

// CallbackPort selects the IPv4 loopback port bound for OAuth authorization callbacks.
// The zero value selects an OS-assigned ephemeral port (allowed for synthetic tests only).
type CallbackPort struct {
	port uint16
}

// EphemeralCallbackPort returns a port value that asks the OS to assign a free loopback port.
func EphemeralCallbackPort() CallbackPort {
	return CallbackPort{port: 0}
}

// FixedCallbackPort constructs a registered non-zero loopback port.
func FixedCallbackPort(port uint16) (CallbackPort, error) {
	if port == 0 {
		return CallbackPort{}, ErrCallbackPortRequired
	}
	return CallbackPort{port: port}, nil
}

// ParseCallbackPortEnv parses an optional callback-port environment value.
// Missing or "0" values select an ephemeral OS-assigned port.
func ParseCallbackPortEnv(value string, present bool) (CallbackPort, error) {
	if !present {
		return EphemeralCallbackPort(), nil
	}
	parsed, err := parseStrictUint16(value)
	if err != nil {
		return CallbackPort{}, ErrInvalidCallbackPort
	}
	return CallbackPort{port: parsed}, nil
}

// ParseRequiredCallbackPortEnv parses EINFACH_MAIL_ENTRA_CALLBACK_PORT for desktop sign-in.
// Missing or zero values are rejected so desktop redirects use a fixed loopback port.
func ParseRequiredCallbackPortEnv(value string, present bool) (CallbackPort, error) {
	if !present {
		return CallbackPort{}, ErrCallbackPortRequired
	}
	parsed, err := parseStrictUint16(value)
	if err != nil {
		return CallbackPort{}, ErrInvalidCallbackPort
	}
	return FixedCallbackPort(parsed)
}

func parseStrictUint16(value string) (uint16, error) {
	if value == "" {
		return 0, ErrInvalidCallbackPort
	}
	for i := range len(value) {
		if value[i] < '0' || value[i] > '9' {
			return 0, ErrInvalidCallbackPort
		}
	}
	parsed, err := strconv.ParseUint(value, 10, 16)
	if err != nil {
		return 0, ErrInvalidCallbackPort
	}
	return uint16(parsed), nil
}

// Number returns the TCP port to bind, where 0 requests an OS-assigned port.
func (p CallbackPort) Number() uint16 {
	return p.port
}

// IsFixed reports whether p requires a specific non-zero registered loopback port.
func (p CallbackPort) IsFixed() bool {
	return p.port != 0
}

// RedirectURI returns the loopback callback URI for a fixed port, or "" if ephemeral.
func (p CallbackPort) RedirectURI() string {
	if !p.IsFixed() {
		return ""
	}
	return FormatLoopbackRedirectURI(p.port)
}

// FormatLoopbackRedirectURI formats the canonical IPv4 loopback callback URI for port.
func FormatLoopbackRedirectURI(port uint16) string {
	return fmt.Sprintf("http://%s:%d%s", CallbackHost, port, CallbackPath)
}

// ValidateLoopbackRedirectURI verifies that rawURI is an exact IPv4 loopback callback URI
// matching expectedPort (when fixed), rejecting localhost, IPv6, userinfo, queries, and fragments.
func ValidateLoopbackRedirectURI(rawURI string, expectedPort CallbackPort) error {
	// Boundary cases: empty URI, wrong scheme (https), localhost hostname, IPv6 ::1,
	// missing or zero port, port mismatch against fixed port, userinfo, query, fragment, wrong path.
	parsed, err := url.Parse(rawURI)
	if err != nil {
		return ErrInvalidRedirectURI
	}
	if parsed.Scheme != "http" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return ErrInvalidRedirectURI
	}
	if parsed.Hostname() != CallbackHost || parsed.Path != CallbackPath || parsed.RawPath != "" {
		return ErrInvalidRedirectURI
	}
	portText := parsed.Port()
	portNum, err := parseStrictUint16(portText)
	if err != nil || portNum == 0 {
		return ErrInvalidRedirectURI
	}
	if expectedPort.IsFixed() && portNum != expectedPort.Number() {
		return ErrInvalidRedirectURI
	}
	if rawURI != FormatLoopbackRedirectURI(portNum) {
		return ErrInvalidRedirectURI
	}
	return nil
}

// PermissionScope identifies a delegated Microsoft Graph permission request.
type PermissionScope int

const (
	// PermissionCurrent requests full delegated mail, calendar, profile, and refresh scopes.
	PermissionCurrent PermissionScope = iota + 1
	// PermissionMailReadWrite requests the full delegated mail and calendar scope set.
	PermissionMailReadWrite
	// PermissionCalendarReadWrite requests the full delegated mail and calendar scope set.
	PermissionCalendarReadWrite
	// PermissionSendMail requests the full delegated mail and calendar scope set.
	PermissionSendMail
)

var fullScopes = []string{
	"Calendars.ReadWrite",
	"Contacts.Read",
	"Mail.ReadWrite",
	"Mail.Send",
	"MailboxSettings.Read",
	"User.Read",
	"offline_access",
}

// scopesWithoutContacts are the delegated scopes of a sign-in that predates
// reading contacts with Contacts.Read.
var scopesWithoutContacts = []string{
	"Calendars.ReadWrite",
	"Mail.ReadWrite",
	"Mail.Send",
	"MailboxSettings.Read",
	"User.Read",
	"offline_access",
}

// legacyScopes are the delegated scopes of a sign-in that predates reading mail
// categories with MailboxSettings.Read.
var legacyScopes = []string{
	"Calendars.ReadWrite",
	"Mail.ReadWrite",
	"Mail.Send",
	"User.Read",
	"offline_access",
}

// Valid reports whether s is one of the defined permission scopes.
func (s PermissionScope) Valid() bool {
	return s >= PermissionCurrent && s <= PermissionSendMail
}

// String returns a safe symbolic name for s.
func (s PermissionScope) String() string {
	switch s {
	case PermissionCurrent:
		return "Current"
	case PermissionMailReadWrite:
		return "MailReadWrite"
	case PermissionCalendarReadWrite:
		return "CalendarReadWrite"
	case PermissionSendMail:
		return "SendMail"
	default:
		return "Unknown"
	}
}

// Scopes returns a fresh sorted slice of the exact delegated Graph scopes for s.
// Returns nil when s is invalid.
func (s PermissionScope) Scopes() []string {
	if !s.Valid() {
		return nil
	}
	out := make([]string, len(fullScopes))
	copy(out, fullScopes)
	return out
}

// LegacyScopes returns a fresh sorted slice of the delegated scopes a refresh
// token granted before MailboxSettings.Read was requested. A silent refresh
// falls back to them so such a sign-in keeps working without that permission.
func LegacyScopes() []string {
	out := make([]string, len(legacyScopes))
	copy(out, legacyScopes)
	return out
}

// FallbackScopeSets returns fresh copies of the scope sets a silent refresh
// tries, in order, after the current scopes fail with invalid_grant: first the
// scopes without Contacts.Read, then LegacyScopes. Each drops the newest
// permission an older refresh token cannot be exchanged for, so such a sign-in
// keeps working.
func FallbackScopeSets() [][]string {
	return [][]string{slices.Clone(scopesWithoutContacts), LegacyScopes()}
}

// Endpoints holds the Microsoft Entra authorization/token endpoints and Graph /me endpoint.
type Endpoints struct {
	Authorization *url.URL
	Token         *url.URL
	GraphMe       *url.URL
}

// MicrosoftEndpoints returns the production Microsoft Entra organizations and Graph v1.0 endpoints.
func MicrosoftEndpoints() Endpoints {
	return Endpoints{
		Authorization: mustParseStaticURL(DefaultAuthorizationEndpoint),
		Token:         mustParseStaticURL(DefaultTokenEndpoint),
		GraphMe:       mustParseStaticURL(DefaultGraphMeEndpoint),
	}
}

func mustParseStaticURL(raw string) *url.URL {
	parsed, err := url.Parse(raw)
	if err != nil {
		panic(fmt.Sprintf("invalid static Microsoft endpoint URL %q: %v", raw, err))
	}
	return parsed
}

// Clone returns a deep copy of e so callers cannot mutate shared URL pointers.
func (e Endpoints) Clone() Endpoints {
	return Endpoints{
		Authorization: cloneURL(e.Authorization),
		Token:         cloneURL(e.Token),
		GraphMe:       cloneURL(e.GraphMe),
	}
}

func cloneURL(u *url.URL) *url.URL {
	if u == nil {
		return nil
	}
	copied := *u
	return &copied
}

// Validate checks that every endpoint is HTTPS with no userinfo or fragment and that GraphMe
// targets /v1.0/me.
func (e Endpoints) Validate() error {
	return e.validate(false)
}

// ValidateLoopback checks endpoints for synthetic test servers, allowing HTTP or HTTPS only on
// literal loopback IP addresses (127.0.0.1 or ::1).
func (e Endpoints) ValidateLoopback() error {
	return e.validate(true)
}

func (e Endpoints) validate(allowLoopbackHTTP bool) error {
	if err := validateEndpointURL(e.Authorization, allowLoopbackHTTP); err != nil {
		return err
	}
	if err := validateEndpointURL(e.Token, allowLoopbackHTTP); err != nil {
		return err
	}
	if err := validateEndpointURL(e.GraphMe, allowLoopbackHTTP); err != nil {
		return err
	}
	if e.GraphMe.Path != "/v1.0/me" {
		return ErrInvalidEndpoint
	}
	return nil
}

func validateEndpointURL(u *url.URL, allowLoopbackHTTP bool) error {
	if u == nil || u.Host == "" || u.User != nil || u.Fragment != "" {
		return ErrInvalidEndpoint
	}
	if u.Scheme == "https" {
		return nil
	}
	if allowLoopbackHTTP && u.Scheme == "http" && isLoopbackIPHost(u.Hostname()) {
		return nil
	}
	return ErrInvalidEndpoint
}

func isLoopbackIPHost(host string) bool {
	addr, err := netip.ParseAddr(strings.TrimSpace(host))
	return err == nil && addr.IsLoopback()
}

// ClientConfig holds validated configuration for a Microsoft Graph OAuth/API client.
type ClientConfig struct {
	ClientID     shared.UUID
	CallbackPort CallbackPort
	Endpoints    Endpoints
}

// NewClientConfig validates clientID and endpoints for general or synthetic test use.
func NewClientConfig(
	clientID shared.UUID,
	callbackPort CallbackPort,
	endpoints Endpoints,
) (ClientConfig, error) {
	if clientID == (shared.UUID{}) {
		return ClientConfig{}, ErrInvalidClientID
	}
	if err := endpoints.Validate(); err != nil {
		return ClientConfig{}, err
	}
	return ClientConfig{
		ClientID:     clientID,
		CallbackPort: callbackPort,
		Endpoints:    endpoints.Clone(),
	}, nil
}

// NewDesktopClientConfig validates configuration for production desktop sign-in,
// requiring a registered non-zero loopback callback port.
func NewDesktopClientConfig(
	clientID shared.UUID,
	callbackPort CallbackPort,
	endpoints Endpoints,
) (ClientConfig, error) {
	if !callbackPort.IsFixed() {
		return ClientConfig{}, ErrCallbackPortRequired
	}
	return NewClientConfig(clientID, callbackPort, endpoints)
}
