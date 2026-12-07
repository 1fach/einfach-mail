package account

import (
	"net"
	"net/url"
	"strconv"
	"strings"
)

// maxDiscoverySeedBytes is the longest seed URL the provider accepts.
const maxDiscoverySeedBytes = 2 << 10

// ExchangeEwsDiscoverySeedHost returns the host that discovery would contact
// first for the Exchange homepage or Autodiscover URL raw: the lower-cased
// host, with the port only when it is not 443. It reports false for a blank or
// unusable URL. The provider owns the authoritative validation; this mirrors
// it so the form can show the destination before discovery starts.
func ExchangeEwsDiscoverySeedHost(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > maxDiscoverySeedBytes || strings.Contains(raw, "#") {
		return "", false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Opaque != "" || u.User != nil || u.Hostname() == "" {
		return "", false
	}
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if port == "" {
		return hostForDisplay(host), true
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return "", false
	}
	if n == 443 {
		return hostForDisplay(host), true
	}
	return net.JoinHostPort(host, strconv.Itoa(n)), true
}

func hostForDisplay(host string) string {
	if strings.Contains(host, ":") {
		return "[" + host + "]"
	}
	return host
}
