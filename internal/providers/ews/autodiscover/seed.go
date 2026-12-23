package autodiscover

import (
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	appaccount "einfach-mail/internal/application/account"
)

var ErrInvalidSeed = errors.New("autodiscover seed URL rejected")

// NormalizeSeedURL returns the POX endpoint named by raw, the user-supplied mail
// server: a bare hostname, an Exchange homepage, or an Autodiscover URL. A blank
// seed yields (nil, nil).
//
// [appaccount.NormalizeExchangeEwsDiscoverySeed] owns the syntax rules: https
// only, no userinfo or fragment, an optional port in 1..=65535, the host
// lower-cased and an explicit :443 dropped. A path already ending in
// /autodiscover/autodiscover.xml keeps its path and query. Any other input is a
// homepage, mapped to the standard POX path. The EWS endpoint is never derived
// from a homepage. It only comes from the POX response.
func NormalizeSeedURL(raw string) (*url.URL, error) {
	seed, _, err := appaccount.NormalizeExchangeEwsDiscoverySeed(raw)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidSeed, err)
	}
	if seed == nil {
		return nil, nil
	}
	if !strings.HasSuffix(strings.ToLower(seed.Path), poxPath) {
		seed.Path, seed.RawQuery = poxPath, ""
	}
	return seed, nil
}

// originKey is the exact-origin trust key of u: the lower-cased host, plus the
// port unless it is the https default. It matches [appaccount.ExchangeEwsOriginKey].
func originKey(u *url.URL) string {
	host := strings.ToLower(u.Hostname())
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	port := u.Port()
	if n, err := strconv.Atoi(port); err == nil {
		port = strconv.Itoa(n)
	}
	if port != "" && port != "443" {
		return host + ":" + port
	}
	return host
}

// canonicalURL is the form used to find duplicate candidates.
func canonicalURL(u *url.URL) string {
	key := "https://" + originKey(u) + strings.ToLower(u.Path)
	if u.RawQuery != "" {
		key += "?" + u.RawQuery
	}
	return key
}
