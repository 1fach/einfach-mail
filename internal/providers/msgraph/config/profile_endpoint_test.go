package config_test

import (
	"net/url"
	"strings"
	"testing"

	"einfach-mail/internal/providers/msgraph/config"
)

func TestProfileEndpointReadsProxyAddressesFromV1(t *testing.T) {
	t.Parallel()
	endpoint, err := url.Parse(config.DefaultGraphMeEndpoint)
	if err != nil {
		t.Fatal(err)
	}
	if endpoint.Path != "/v1.0/me" || strings.Contains(config.DefaultGraphMeEndpoint, "beta") {
		t.Errorf("profile endpoint path = %q, want /v1.0/me and never beta", endpoint.Path)
	}
	want := []string{"id", "displayName", "mail", "userPrincipalName", "proxyAddresses"}
	if got := strings.Split(endpoint.Query().Get("$select"), ","); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("$select = %q, want %q", got, want)
	}
}
