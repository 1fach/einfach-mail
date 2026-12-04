package auth

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// Typed authentication failures surfaced from 401 responses.
var (
	// ErrAuthFailed reports rejected credentials without a more specific cause.
	ErrAuthFailed = errors.New("authentication failed")
	// ErrGrantRevoked reports a revoked or expired OAuth2 grant (invalid_grant).
	ErrGrantRevoked = errors.New("oauth grant revoked")
	// ErrPasswordExpired is matched by [*PasswordExpiredError].
	ErrPasswordExpired = errors.New("password expired")
)

// PasswordExpiredError reports X-MS-Credential-Service-CredExpired. ServiceURL
// is the validated https password-change page, or empty.
type PasswordExpiredError struct {
	ServiceURL string
}

func (e *PasswordExpiredError) Error() string { return ErrPasswordExpired.Error() }

// Is matches [ErrPasswordExpired].
func (e *PasswordExpiredError) Is(target error) bool { return target == ErrPasswordExpired }

// Diagnostics holds the Exchange credential headers of one response.
type Diagnostics struct {
	PasswordExpired bool
	// ServiceURL is X-MS-Credential-Service-Url when it is a valid https URL.
	ServiceURL string
	// ExpiresInDays is X-MS-Credentials-Expire; HasExpiry reports its presence.
	ExpiresInDays int
	HasExpiry     bool
	// Code, Reason, and Category come from X-MS-DIAGNOSTICS
	// (`2000008;reason="...";error_category="invalid_token"`).
	Code     string
	Reason   string
	Category string
}

// ParseDiagnostics reads the Exchange credential diagnostic headers.
func ParseDiagnostics(h http.Header) Diagnostics {
	d := Diagnostics{
		PasswordExpired: strings.EqualFold(strings.TrimSpace(h.Get("X-MS-Credential-Service-CredExpired")), "true"),
		ServiceURL:      httpsURLOrEmpty(h.Get("X-MS-Credential-Service-Url")),
	}
	if days, err := strconv.Atoi(strings.TrimSpace(h.Get("X-MS-Credentials-Expire"))); err == nil {
		d.ExpiresInDays, d.HasExpiry = days, true
	}
	d.Code, d.Reason, d.Category = parseMSDiagnostics(h.Get("X-MS-DIAGNOSTICS"))
	if d.Category == "" {
		if ch, ok := Find(ParseChallenges(h), SchemeBearer); ok {
			d.Category = ch.Params["error"]
		}
	}
	return d
}

// Err maps diagnostics to the typed error for a 401 response.
func (d Diagnostics) Err() error {
	switch {
	case d.PasswordExpired:
		return &PasswordExpiredError{ServiceURL: d.ServiceURL}
	case d.Category == "invalid_grant":
		return ErrGrantRevoked
	default:
		return ErrAuthFailed
	}
}

func parseMSDiagnostics(value string) (code, reason, category string) {
	parts := splitDiagnostics(value)
	if len(parts) == 0 {
		return "", "", ""
	}
	code = strings.TrimSpace(parts[0])
	for _, part := range parts[1:] {
		name, raw, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		raw = strings.TrimSpace(raw)
		if unquoted, quoted := unquote(raw); quoted {
			raw = unquoted
		}
		switch strings.ToLower(strings.TrimSpace(name)) {
		case "reason":
			reason = raw
		case "error_category":
			category = raw
		}
	}
	return code, reason, category
}

// splitDiagnostics splits on semicolons outside quoted strings.
func splitDiagnostics(value string) []string {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	parts := []string{}
	start, inQuotes := 0, false
	for i, r := range value {
		switch {
		case r == '"':
			inQuotes = !inQuotes
		case r == ';' && !inQuotes:
			parts = append(parts, value[start:i])
			start = i + 1
		}
	}
	return append(parts, value[start:])
}

func httpsURLOrEmpty(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return ""
	}
	return u.String()
}
