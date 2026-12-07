package calendar

import (
	"errors"
	"fmt"

	"einfach-mail/internal/domain/shared"
)

// ErrInvalidOnlineMeetingProvider reports an online meeting provider the
// application cannot ask a calendar server to create.
var ErrInvalidOnlineMeetingProvider = errors.New("calendar online meeting provider is not recognized")

// OnlineMeetingProvider is a service a calendar server can host an event's
// online meeting on. Its wire values are Microsoft Graph v1.0
// onlineMeetingProviderType names.
type OnlineMeetingProvider int

const (
	// OnlineMeetingProviderTeamsForBusiness is Microsoft Teams for work or school.
	OnlineMeetingProviderTeamsForBusiness OnlineMeetingProvider = iota + 1
	// OnlineMeetingProviderSkypeForBusiness is Skype for Business.
	OnlineMeetingProviderSkypeForBusiness
	// OnlineMeetingProviderSkypeForConsumer is Skype for consumers.
	OnlineMeetingProviderSkypeForConsumer
)

var onlineMeetingProviderWireValues = map[OnlineMeetingProvider]string{
	OnlineMeetingProviderTeamsForBusiness: "teamsForBusiness",
	OnlineMeetingProviderSkypeForBusiness: "skypeForBusiness",
	OnlineMeetingProviderSkypeForConsumer: "skypeForConsumer",
}

// ParseOnlineMeetingProvider maps an exact-case wire value to a provider.
//
// It returns false for an empty value, "unknown", "unknownFutureValue", and
// any other value this version cannot ask a server to create.
func ParseOnlineMeetingProvider(value string) (OnlineMeetingProvider, bool) {
	for provider, wire := range onlineMeetingProviderWireValues {
		if wire == value {
			return provider, true
		}
	}
	return 0, false
}

// Valid reports whether the provider is one of the defined values.
func (p OnlineMeetingProvider) Valid() bool {
	_, ok := onlineMeetingProviderWireValues[p]
	return ok
}

// WireValue returns the Microsoft Graph v1.0 name, or "" for an invalid provider.
func (p OnlineMeetingProvider) WireValue() string { return onlineMeetingProviderWireValues[p] }

func (p OnlineMeetingProvider) String() string {
	if wire := p.WireValue(); wire != "" {
		return wire
	}
	return fmt.Sprintf("OnlineMeetingProvider(%d)", int(p))
}

// OnlineMeetingSupport is whether a calendar server lets the signed-in user
// add an online meeting to new events, and with which provider by default.
// The zero value is unsupported.
type OnlineMeetingSupport struct {
	allowed         bool
	defaultProvider OnlineMeetingProvider
}

// UnsupportedOnlineMeetings reports that the account cannot add online meetings.
func UnsupportedOnlineMeetings() OnlineMeetingSupport { return OnlineMeetingSupport{} }

// AllowedOnlineMeetings reports that the account can add online meetings with defaultProvider.
//
// It returns ErrInvalidOnlineMeetingProvider when defaultProvider is not a defined provider.
func AllowedOnlineMeetings(defaultProvider OnlineMeetingProvider) (OnlineMeetingSupport, error) {
	if !defaultProvider.Valid() {
		return OnlineMeetingSupport{}, ErrInvalidOnlineMeetingProvider
	}
	return OnlineMeetingSupport{allowed: true, defaultProvider: defaultProvider}, nil
}

// Allowed reports whether the account can add online meetings.
func (s OnlineMeetingSupport) Allowed() bool { return s.allowed }

// DefaultProvider returns the provider to request, and false when meetings are unsupported.
func (s OnlineMeetingSupport) DefaultProvider() (OnlineMeetingProvider, bool) {
	return s.defaultProvider, s.allowed
}

func (s OnlineMeetingSupport) String() string {
	if s.allowed {
		return "OnlineMeetingSupport{Allowed}"
	}
	return "OnlineMeetingSupport{Unsupported}"
}

// Format prints the redacted form for every verb.
func (s OnlineMeetingSupport) Format(state fmt.State, _ rune) {
	shared.WriteFormatted(state, s.String())
}

// OnlineMeetingSettingKind is what a draft asks of an event's online meeting.
type OnlineMeetingSettingKind int

const (
	// OnlineMeetingUnspecified leaves the online meeting out of the request.
	OnlineMeetingUnspecified OnlineMeetingSettingKind = iota
	// OnlineMeetingOff turns the online meeting off.
	OnlineMeetingOff
	// OnlineMeetingOn adds an online meeting with a provider.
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

// DisableOnlineMeeting requests that the event has no online meeting.
func DisableOnlineMeeting() OnlineMeetingSetting { return OnlineMeetingSetting{kind: OnlineMeetingOff} }

// EnableOnlineMeeting requests an online meeting hosted by provider.
//
// It returns ErrInvalidOnlineMeetingProvider when provider is not a defined provider.
func EnableOnlineMeeting(provider OnlineMeetingProvider) (OnlineMeetingSetting, error) {
	if !provider.Valid() {
		return OnlineMeetingSetting{}, ErrInvalidOnlineMeetingProvider
	}
	return OnlineMeetingSetting{kind: OnlineMeetingOn, provider: provider}, nil
}

// Kind returns whether the online meeting is unspecified, off, or on.
func (s OnlineMeetingSetting) Kind() OnlineMeetingSettingKind { return s.kind }

// IsSpecified reports whether the setting asks for an online meeting write.
func (s OnlineMeetingSetting) IsSpecified() bool { return s.kind != OnlineMeetingUnspecified }

// Provider returns the requested provider, and false unless the setting turns the meeting on.
func (s OnlineMeetingSetting) Provider() (OnlineMeetingProvider, bool) {
	return s.provider, s.kind == OnlineMeetingOn
}

// Matches reports whether an event's actual online meeting state already
// satisfies the setting. An unspecified setting matches either state.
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

// Format prints the redacted form for every verb.
func (s OnlineMeetingSetting) Format(state fmt.State, _ rune) {
	shared.WriteFormatted(state, s.String())
}
