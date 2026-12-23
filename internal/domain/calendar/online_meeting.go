package calendar

import (
	"errors"
	"fmt"

	"einfach-mail/internal/domain/shared"
)

var ErrInvalidOnlineMeetingProvider = errors.New("calendar online meeting provider is not recognized")

// OnlineMeetingProvider is a service that hosts an online meeting. Its wire
// values are Microsoft Graph v1.0 onlineMeetingProviderType names.
type OnlineMeetingProvider int

const (
	OnlineMeetingProviderTeamsForBusiness OnlineMeetingProvider = iota + 1
	OnlineMeetingProviderSkypeForBusiness
	OnlineMeetingProviderSkypeForConsumer
)

var onlineMeetingProviderWireValues = map[OnlineMeetingProvider]string{
	OnlineMeetingProviderTeamsForBusiness: "teamsForBusiness",
	OnlineMeetingProviderSkypeForBusiness: "skypeForBusiness",
	OnlineMeetingProviderSkypeForConsumer: "skypeForConsumer",
}

// ParseOnlineMeetingProvider matches the wire value in exact case. It returns
// false for "", "unknown", "unknownFutureValue", and any other value this
// version cannot ask a server to create.
func ParseOnlineMeetingProvider(value string) (OnlineMeetingProvider, bool) {
	for provider, wire := range onlineMeetingProviderWireValues {
		if wire == value {
			return provider, true
		}
	}
	return 0, false
}

func (p OnlineMeetingProvider) Valid() bool {
	_, ok := onlineMeetingProviderWireValues[p]
	return ok
}

// WireValue returns "" for an invalid provider.
func (p OnlineMeetingProvider) WireValue() string { return onlineMeetingProviderWireValues[p] }

func (p OnlineMeetingProvider) String() string {
	if wire := p.WireValue(); wire != "" {
		return wire
	}
	return fmt.Sprintf("OnlineMeetingProvider(%d)", int(p))
}

// OnlineMeetingSupport is whether a server lets the signed-in user add an online
// meeting to new events, and with which provider by default. The zero value is
// unsupported.
type OnlineMeetingSupport struct {
	allowed         bool
	defaultProvider OnlineMeetingProvider
}

func UnsupportedOnlineMeetings() OnlineMeetingSupport { return OnlineMeetingSupport{} }

func AllowedOnlineMeetings(defaultProvider OnlineMeetingProvider) (OnlineMeetingSupport, error) {
	if !defaultProvider.Valid() {
		return OnlineMeetingSupport{}, ErrInvalidOnlineMeetingProvider
	}
	return OnlineMeetingSupport{allowed: true, defaultProvider: defaultProvider}, nil
}

func (s OnlineMeetingSupport) Allowed() bool { return s.allowed }

func (s OnlineMeetingSupport) DefaultProvider() (OnlineMeetingProvider, bool) {
	return s.defaultProvider, s.allowed
}

func (s OnlineMeetingSupport) String() string {
	if s.allowed {
		return "OnlineMeetingSupport{Allowed}"
	}
	return "OnlineMeetingSupport{Unsupported}"
}

func (s OnlineMeetingSupport) Format(state fmt.State, _ rune) {
	shared.WriteFormatted(state, s.String())
}

type OnlineMeetingSettingKind int

const (
	// OnlineMeetingUnspecified leaves the online meeting out of the request.
	OnlineMeetingUnspecified OnlineMeetingSettingKind = iota
	OnlineMeetingOff
	OnlineMeetingOn
)

func (k OnlineMeetingSettingKind) String() string {
	switch k {
	case OnlineMeetingUnspecified:
		return "Unspecified"
	case OnlineMeetingOff:
		return "Off"
	case OnlineMeetingOn:
		return "On"
	default:
		return fmt.Sprintf("OnlineMeetingSettingKind(%d)", int(k))
	}
}

// OnlineMeetingSetting is the online meeting a draft requests. The zero value
// is OnlineMeetingUnspecified.
type OnlineMeetingSetting struct {
	kind     OnlineMeetingSettingKind
	provider OnlineMeetingProvider
}

func DisableOnlineMeeting() OnlineMeetingSetting { return OnlineMeetingSetting{kind: OnlineMeetingOff} }

func EnableOnlineMeeting(provider OnlineMeetingProvider) (OnlineMeetingSetting, error) {
	if !provider.Valid() {
		return OnlineMeetingSetting{}, ErrInvalidOnlineMeetingProvider
	}
	return OnlineMeetingSetting{kind: OnlineMeetingOn, provider: provider}, nil
}

func (s OnlineMeetingSetting) Kind() OnlineMeetingSettingKind { return s.kind }

func (s OnlineMeetingSetting) IsSpecified() bool { return s.kind != OnlineMeetingUnspecified }

func (s OnlineMeetingSetting) Provider() (OnlineMeetingProvider, bool) {
	return s.provider, s.kind == OnlineMeetingOn
}

func (s OnlineMeetingSetting) Matches(actualOnline bool) bool {
	switch s.kind {
	case OnlineMeetingOff:
		return !actualOnline
	case OnlineMeetingOn:
		return actualOnline
	default:
		return true
	}
}

func (s OnlineMeetingSetting) String() string {
	if s.kind == OnlineMeetingOn {
		return "OnlineMeetingSetting{On(" + shared.Redacted + ")}"
	}
	return "OnlineMeetingSetting{" + s.kind.String() + "}"
}

func (s OnlineMeetingSetting) Format(state fmt.State, _ rune) {
	shared.WriteFormatted(state, s.String())
}
