package wire

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"

	"einfach-mail/internal/domain/account"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/msgraph/auth"
	"einfach-mail/internal/providers/msgraph/transport"
)

// API executes validated Microsoft Graph v1.0 wire calls and maps responses into domain types.
type API struct {
	authority transport.Authority
	transport *transport.Client
}

// NewAPI constructs a Graph wire API client bound to authority and client.
func NewAPI(authority transport.Authority, client *transport.Client) *API {
	return &API{
		authority: authority,
		transport: client,
	}
}

// Authority returns the configured Graph authority.
func (a *API) Authority() transport.Authority {
	return a.authority
}

// LoadProfile fetches GET /me and maps it into a provider-independent account.Profile.
func (a *API) LoadProfile(
	ctx context.Context,
	endpoint *url.URL,
	token *auth.AccessToken,
) (account.Profile, error) {
	profileURL, err := a.authority.ProfileURL(endpoint)
	if err != nil {
		return account.Profile{}, err
	}
	body, err := a.transport.Get(ctx, transport.ReadProfile, profileURL, token)
	if err != nil {
		return account.Profile{}, err
	}
	return DecodeUserProfile(body)
}

// WireUserProfile is the Graph /me JSON response payload.
type WireUserProfile struct {
	ID                *string  `json:"id"`
	DisplayName       *string  `json:"displayName"`
	Mail              *string  `json:"mail"`
	UserPrincipalName *string  `json:"userPrincipalName"`
	ProxyAddresses    []string `json:"proxyAddresses"`
}

// DecodeUserProfile decodes a Graph /me JSON payload into an account.Profile.
func DecodeUserProfile(raw []byte) (account.Profile, error) {
	var wire WireUserProfile
	if err := json.Unmarshal(raw, &wire); err != nil {
		return account.Profile{}, transport.ErrInvalidResponse
	}
	if wire.ID == nil {
		return account.Profile{}, transport.ErrInvalidRecord
	}
	accountID, err := shared.NewAccountID(*wire.ID)
	if err != nil {
		return account.Profile{}, transport.ErrInvalidRecord
	}
	identity := account.Identity{
		DisplayName:       derefString(wire.DisplayName),
		MailboxAddress:    derefString(wire.Mail),
		UserPrincipalName: derefString(wire.UserPrincipalName),
		Aliases:           smtpProxyAddresses(wire.ProxyAddresses),
	}
	profile, err := account.NewProfile(accountID, identity, GraphAccountCapabilities())
	if err != nil {
		return account.Profile{}, transport.ErrInvalidRecord
	}
	return profile, nil
}

// smtpProxyAddresses returns the address of each SMTP proxy address. Exchange
// marks the primary one SMTP: and the others smtp:. SIP:, X500:, SPO: and any
// other scheme name something the account cannot send from, so they are dropped.
// The profile discards values that are not one valid address.
func smtpProxyAddresses(proxyAddresses []string) []string {
	var addresses []string
	for _, proxy := range proxyAddresses {
		scheme, address, found := strings.Cut(strings.TrimSpace(proxy), ":")
		if found && strings.EqualFold(scheme, "smtp") {
			addresses = append(addresses, address)
		}
	}
	return addresses
}

func derefString(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
