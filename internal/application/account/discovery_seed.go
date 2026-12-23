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

const (
	maxDNSNameBytes  = 253
	maxDNSLabelBytes = 63
)

// NormalizeExchangeEwsDiscoverySeed validates the optional "Mail server" seed
// and returns the HTTPS URL it names with its canonical origin host. A blank
// seed yields (nil, "", nil), and every failure wraps
// [ErrInvalidDiscoverySeed].
//
// The seed is a plain https URL or a bare host read as https, such as
// mail.example.com:8443/owa or [2001:db8::1]. Rejecting userinfo also blocks a
// pasted email address. The returned URL keeps the input's path and query. It
// never names an EWS endpoint.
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
// first for raw, so the form can show it before discovery starts.
func ExchangeEwsDiscoverySeedHost(raw string) (string, bool) {
	_, host, err := NormalizeExchangeEwsDiscoverySeed(raw)
	return host, err == nil && host != ""
}

// ExchangeEwsOriginKey returns the exact-origin key of an https URL: the
// lower-cased host, bracketed for IPv6, and any port but 443. It reports false
// for a URL that is not https, or has userinfo, a fragment, no host, or an
// invalid port.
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

// checkBareHost requires a dot, so scheme-like text such as http:80 or foo is
// not mistaken for a host.
func checkBareHost(authority string) error {
	host, port, hasPort := strings.Cut(authority, ":")
	if _, valid := optionalPort(port); hasPort && (!valid || port == "") {
		// This also rejects an unbracketed IPv6 literal, whose "port" holds colons.
		return invalidSeed("invalid port")
	}
	if !strings.Contains(host, ".") || !validDNSName(host) {
		return invalidSeed("invalid host")
	}
	return nil
}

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

// mustPort needs a u whose port was already validated.
func mustPort(u *url.URL) int {
	port, _ := optionalPort(u.Port())
	return port
}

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
