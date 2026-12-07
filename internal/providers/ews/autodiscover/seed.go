package autodiscover

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
)

// ErrInvalidSeed reports a seed URL that [NormalizeSeedURL] rejected.
var ErrInvalidSeed = errors.New("autodiscover seed URL rejected")

// NormalizeSeedURL validates the user-supplied Exchange homepage or
// Autodiscover URL and returns the POX endpoint it names. A blank seed yields
// (nil, nil).
//
// The seed must be a plain https URL without userinfo or fragment. The host is
// lower-cased and an explicit :443 dropped. A URL whose path already ends in
// /autodiscover/autodiscover.xml keeps its path and query; any other URL is
// treated as a homepage and mapped to the standard POX path. The EWS endpoint
// is never derived from a homepage; it only comes from the POX response.
func NormalizeSeedURL(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	if len(raw) > maxRedirectURLBytes {
		return nil, fmt.Errorf("%w: longer than %d bytes", ErrInvalidSeed, maxRedirectURLBytes)
	}
	if strings.Contains(raw, "#") {
		return nil, fmt.Errorf("%w: fragment", ErrInvalidSeed)
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidSeed, err)
	}
	switch {
	case u.Scheme != "https":
		return nil, fmt.Errorf("%w: scheme %q is not https", ErrInvalidSeed, u.Scheme)
	case u.Opaque != "":
		return nil, fmt.Errorf("%w: opaque URL", ErrInvalidSeed)
	case u.User != nil:
		return nil, fmt.Errorf("%w: userinfo", ErrInvalidSeed)
	case u.Hostname() == "":
		return nil, fmt.Errorf("%w: missing host", ErrInvalidSeed)
	}
	host := strings.ToLower(u.Hostname())
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if port := u.Port(); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return nil, fmt.Errorf("%w: port %q", ErrInvalidSeed, port)
		}
		if n != 443 {
			host = net.JoinHostPort(strings.Trim(host, "[]"), strconv.Itoa(n))
		}
	}
	seed := &url.URL{Scheme: "https", Host: host, Path: poxPath}
	if strings.HasSuffix(strings.ToLower(u.Path), poxPath) {
		seed.Path, seed.RawQuery = u.Path, u.RawQuery
	}
	return seed, nil
}

// originKey is the exact-origin trust key of u: the lower-cased host, plus the
// port unless it is the https default.
func originKey(u *url.URL) string {
	host := strings.ToLower(u.Hostname())
	if port := u.Port(); port != "" && port != "443" {
		return net.JoinHostPort(host, port)
	}
	return host
}

// canonicalURL is the form two candidates are compared in to find duplicates.
func canonicalURL(u *url.URL) string {
	key := "https://" + originKey(u) + strings.ToLower(u.Path)
	if u.RawQuery != "" {
		key += "?" + u.RawQuery
	}
	return key
}
