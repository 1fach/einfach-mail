// Package auth holds the pluggable EWS authentication schemes: NTLMv2 with
// Extended Protection for Authentication, TLS-only Basic, OAuth2 Bearer, and
// the connection-oriented handshake contract a Kerberos/SPNEGO scheme plugs
// into. It also parses RFC 7235 challenges, Exchange credential diagnostics,
// and stores per-account secrets.
package auth

import (
	"context"
	"crypto/tls"
	"errors"
	"net/http"
	"strings"
)

// Scheme is an HTTP authentication scheme name in canonical spelling.
type Scheme string

// Schemes understood by this package, strongest first in [Strength] order.
const (
	SchemeBearer    Scheme = "Bearer"
	SchemeNegotiate Scheme = "Negotiate"
	SchemeNTLM      Scheme = "NTLM"
	SchemeBasic     Scheme = "Basic"
)

// Strength ranks a scheme; higher is stronger. Unknown schemes rank zero.
func (s Scheme) Strength() int {
	switch s {
	case SchemeBearer:
		return 4
	case SchemeNegotiate:
		return 3
	case SchemeNTLM:
		return 2
	case SchemeBasic:
		return 1
	default:
		return 0
	}
}

// ConnectionOriented reports whether the scheme authenticates a TCP
// connection rather than a single request, which forbids HTTP/2 multiplexing.
func (s Scheme) ConnectionOriented() bool {
	return s == SchemeNTLM || s == SchemeNegotiate
}

// Authenticator is implemented by every scheme. A concrete authenticator also
// implements exactly one of [HeaderAuthenticator] or [ConnectionAuthenticator].
type Authenticator interface {
	Scheme() Scheme
}

// HeaderAuthenticator authorizes each request independently (Basic, Bearer).
type HeaderAuthenticator interface {
	Authenticator
	// Authorize sets the Authorization header on req.
	Authorize(ctx context.Context, req *http.Request) error
	// Renew reacts to a 401 response. It returns true when credentials changed
	// and one retry is worthwhile, false when retrying cannot help, or a typed
	// error such as [ErrGrantRevoked].
	Renew(ctx context.Context, resp *http.Response) (bool, error)
}

// ConnectionAuthenticator authenticates one pinned TLS connection with a
// multi-leg handshake (NTLM, Negotiate/SPNEGO).
type ConnectionAuthenticator interface {
	Authenticator
	NewHandshake(target Target) (Handshake, error)
}

// Target identifies the server side of one connection-oriented handshake.
type Target struct {
	// SPN is the service principal name, for example "HTTP/mail.example.com".
	SPN string
	// TLS is the state of the exact connection the handshake runs on. It
	// supplies the RFC 5929 tls-server-end-point channel binding.
	TLS *tls.ConnectionState
}

// Handshake is one connection-scoped authentication exchange.
type Handshake interface {
	// Initial returns the first client token (NTLM NEGOTIATE_MESSAGE).
	Initial() ([]byte, error)
	// Respond consumes a server token and returns the next client token.
	Respond(serverToken []byte) ([]byte, error)
}

// ErrInsecureTransport reports an attempt to send credentials without TLS.
var ErrInsecureTransport = errors.New("credentials require an https connection")

// ServicePrincipalName returns "HTTP/<lowercase-host>" for an https URL host,
// keeping a non-default port and dropping ":443".
func ServicePrincipalName(hostPort string) string {
	host := strings.ToLower(hostPort)
	host = strings.TrimSuffix(host, ":443")
	return "HTTP/" + host
}
