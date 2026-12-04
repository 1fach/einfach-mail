package autodiscover

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// Redirect and address limits.
const (
	maxRedirectURLBytes  = 2 << 10
	maxRedirects         = 5
	maxEmailAddressBytes = 320
)

// Redirect errors.
var (
	ErrInvalidRedirect  = errors.New("autodiscover redirect target rejected")
	ErrTooManyRedirects = errors.New("autodiscover redirect chain too long")
	ErrRedirectCycle    = errors.New("autodiscover redirect cycle")
	ErrInvalidMailbox   = errors.New("not a valid mailbox address")
	errMissingRedirect  = errors.New("autodiscover probe did not redirect")
)

// isRedirectStatus reports the HTTP redirects autodiscover follows.
func isRedirectStatus(code int) bool {
	switch code {
	case http.StatusMovedPermanently, http.StatusFound, http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		return true
	}
	return false
}

// redirectTarget validates raw (resolved against base when relative) as an
// https URL that may receive credentials.
func redirectTarget(raw string, base *url.URL) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > maxRedirectURLBytes {
		return nil, fmt.Errorf("%w: empty or longer than %d bytes", ErrInvalidRedirect, maxRedirectURLBytes)
	}
	if strings.Contains(raw, "#") {
		return nil, fmt.Errorf("%w: fragment", ErrInvalidRedirect)
	}
	ref, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidRedirect, err)
	}
	target := ref
	if base != nil {
		target = base.ResolveReference(ref)
	}
	switch {
	case target.Scheme != "https":
		return nil, fmt.Errorf("%w: scheme %q is not https", ErrInvalidRedirect, target.Scheme)
	case target.User != nil:
		return nil, fmt.Errorf("%w: userinfo", ErrInvalidRedirect)
	case target.Hostname() == "":
		return nil, fmt.Errorf("%w: missing host", ErrInvalidRedirect)
	}
	if port := target.Port(); port != "" {
		if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
			return nil, fmt.Errorf("%w: port %q", ErrInvalidRedirect, port)
		}
	}
	return target, nil
}

// splitAddress returns the trimmed address and its lower-cased ASCII
// domain, which becomes part of probe URLs.
func splitAddress(addr string) (string, string, error) {
	addr = strings.TrimSpace(addr)
	at := strings.LastIndexByte(addr, '@')
	if at < 1 || len(addr) > maxEmailAddressBytes || strings.ContainsAny(addr[:at], " \t\r\n") {
		return "", "", ErrInvalidMailbox
	}
	domain := strings.ToLower(addr[at+1:])
	if !validDomain(domain) {
		return "", "", ErrInvalidMailbox
	}
	return addr, domain, nil
}

func validDomain(domain string) bool {
	labels := strings.Split(domain, ".")
	if len(labels) < 2 {
		return false
	}
	for _, label := range labels {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, r := range label {
			if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
				return false
			}
		}
	}
	return true
}
