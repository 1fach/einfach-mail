package account

import (
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"unicode"
)

// maxDiscoverySeedBytes is the longest seed the provider accepts.
const maxDiscoverySeedBytes = 2 << 10

// Longest DNS name and label, in bytes.
const (
	maxDNSNameBytes  = 253
	maxDNSLabelBytes = 63
)

// NormalizeExchangeEwsDiscoverySeed validates the optional "Mail server" seed
// and returns the HTTPS URL it names together with its canonical origin host.
// A blank seed yields (nil, "", nil).
//
// The seed is either a plain https URL or a bare host such as
// mail.example.com, mail.example.com:8443/owa or [2001:db8::1]. A bare host is
// read as https. It rejects other schemes, userinfo (which also blocks a
// pasted email address), fragments, whitespace, control characters,
// backslashes, a bare name with no dot, an unbracketed IPv6 literal, and a port
// outside 1..=65535 or written with anything but ASCII digits. Every failure
// wraps [ErrInvalidDiscoverySeed].
//
// The origin host is lower-cased, wraps IPv6 in brackets, drops an explicit
// :443 and keeps any other port. The returned URL keeps the path and query of
// the input; it never names an EWS endpoint.
func NormalizeExchangeEwsDiscoverySeed(raw string) (*url.URL, string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, "", nil
	}
	if len(raw) > maxDiscoverySeedBytes {
		return nil, "", invalidSeed("longer than %d bytes", maxDiscoverySeedBytes)
	}
	if strings.ContainsFunc(raw, func(r rune) bool {
		return r == '#' || r == '\\' || unicode.IsSpace(r) || unicode.IsControl(r)
	}) {
		return nil, "", invalidSeed("forbidden character")
	}
	if strings.HasPrefix(raw, "//") {
		return nil, "", invalidSeed("scheme-relative URL")
	}
	var (
		u   *url.URL
		err error
	)
	if strings.Contains(raw, "://") {
		u, err = parseSeedURL(raw)
	} else {
		u, err = parseBareSeed(raw)
	}
	if err != nil {
		return nil, "", err
	}
	origin := canonicalOrigin(u.Hostname(), mustPort(u))
	return &url.URL{Scheme: "https", Host: origin, Path: u.Path, RawQuery: u.RawQuery}, origin, nil
}

// ExchangeEwsDiscoverySeedHost returns the host that discovery would contact
// first for the mail server raw: the lower-cased host, with the port only when
// it is not 443. It reports false for a blank or unusable seed, so the form can
// show the destination before discovery starts.
func ExchangeEwsDiscoverySeedHost(raw string) (string, bool) {
	_, host, err := NormalizeExchangeEwsDiscoverySeed(raw)
	return host, err == nil && host != ""
}

// ExchangeEwsOriginKey returns the exact-origin key of an https URL: the
// lower-cased host, bracketed for IPv6, plus the port unless it is 443. It
// reports false for a URL that is not https, or has userinfo, a fragment, an
// opaque form, no host, or an invalid port.
func ExchangeEwsOriginKey(rawHTTPSURL string) (string, bool) {
	if strings.Contains(rawHTTPSURL, "#") {
		return "", false
	}
	u, err := url.Parse(rawHTTPSURL)
	if err != nil || !strings.EqualFold(u.Scheme, "https") || u.Opaque != "" || u.User != nil || u.Hostname() == "" {
		return "", false
	}
	port, ok := optionalPort(u.Port())
	if !ok {
		return "", false
	}
	return canonicalOrigin(u.Hostname(), port), true
}

func invalidSeed(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidDiscoverySeed, fmt.Sprintf(format, args...))
}

// parseSeedURL validates a seed written as a full https URL.
func parseSeedURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	switch {
	case err != nil:
		return nil, invalidSeed("unparsable URL")
	case !strings.EqualFold(u.Scheme, "https"):
		return nil, invalidSeed("scheme is not https")
	case u.Opaque != "" || u.User != nil || u.Hostname() == "":
		return nil, invalidSeed("opaque URL, userinfo or missing host")
	}
	if _, ok := optionalPort(u.Port()); !ok {
		return nil, invalidSeed("invalid port")
	}
	if net.ParseIP(u.Hostname()) == nil && !validDNSName(u.Hostname()) {
		return nil, invalidSeed("invalid host")
	}
	return u, nil
}

// parseBareSeed validates a seed written without a scheme and reads it as https.
func parseBareSeed(raw string) (*url.URL, error) {
	if strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "?") {
		return nil, invalidSeed("missing host")
	}
	authority := raw
	if i := strings.IndexAny(raw, "/?"); i >= 0 {
		authority = raw[:i]
	}
	if strings.Contains(authority, "@") {
		return nil, invalidSeed("userinfo")
	}
	bracketed := strings.HasPrefix(authority, "[")
	if !bracketed {
		if err := checkBareHost(authority); err != nil {
			return nil, err
		}
	}
	u, err := url.Parse("https://" + raw)
	switch {
	case err != nil:
		return nil, invalidSeed("unparsable host")
	case u.Opaque != "" || u.User != nil:
		return nil, invalidSeed("opaque URL or userinfo")
	}
	if _, ok := optionalPort(u.Port()); !ok {
		return nil, invalidSeed("invalid port")
	}
	if bracketed && net.ParseIP(u.Hostname()) == nil {
		return nil, invalidSeed("invalid IPv6 literal")
	}
	return u, nil
}

// checkBareHost validates an unbracketed host[:port] authority. A bare name
// needs a dot, so scheme-like text such as http:80 or foo is not mistaken for a host.
func checkBareHost(authority string) error {
	host, port, hasPort := strings.Cut(authority, ":")
	if hasPort {
		if strings.Contains(port, ":") {
			return invalidSeed("unbracketed IPv6 or extra colon")
		}
		if _, valid := optionalPort(port); !valid || port == "" {
			return invalidSeed("invalid port")
		}
	}
	if !strings.Contains(host, ".") || !validDNSName(host) {
		return invalidSeed("invalid host")
	}
	return nil
}

// optionalPort parses an empty port, which yields 0, or an ASCII-digit port in 1..=65535.
func optionalPort(port string) (int, bool) {
	if port == "" {
		return 0, true
	}
	for _, r := range port {
		if r < '0' || r > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(port)
	return n, err == nil && n >= 1 && n <= 65535
}

// mustPort returns the already validated port of u, or 0 when it has none.
func mustPort(u *url.URL) int {
	port, _ := optionalPort(u.Port())
	return port
}

// canonicalOrigin builds the host[:port] form of an origin; port 0 means none.
func canonicalOrigin(hostname string, port int) string {
	host := strings.ToLower(hostname)
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if port == 0 || port == 443 {
		return host
	}
	return host + ":" + strconv.Itoa(port)
}

// validDNSName reports whether name is dot-separated ASCII letter, digit and
// hyphen labels of 1..=63 bytes that neither start nor end with a hyphen.
func validDNSName(name string) bool {
	if len(name) == 0 || len(name) > maxDNSNameBytes {
		return false
	}
	for label := range strings.SplitSeq(name, ".") {
		if len(label) == 0 || len(label) > maxDNSLabelBytes || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, r := range label {
			if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-') {
				return false
			}
		}
	}
	return true
}
