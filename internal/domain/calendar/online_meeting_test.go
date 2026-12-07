package calendar_test

import (
	"errors"
	"testing"

	"einfach-mail/internal/domain/calendar"
	"einfach-mail/internal/domain/shared/redacttest"
)

func TestOnlineMeetingProviderWireValues(t *testing.T) {
	t.Parallel()
	for provider, wire := range map[calendar.OnlineMeetingProvider]string{
		calendar.OnlineMeetingProviderTeamsForBusiness: "teamsForBusiness",
		calendar.OnlineMeetingProviderSkypeForBusiness: "skypeForBusiness",
		calendar.OnlineMeetingProviderSkypeForConsumer: "skypeForConsumer",
	} {
		if !provider.Valid() || provider.WireValue() != wire || provider.String() != wire {
			t.Errorf("%v: valid %v, wire %q", provider, provider.Valid(), provider.WireValue())
		}
		if parsed, ok := calendar.ParseOnlineMeetingProvider(wire); !ok || parsed != provider {
			t.Errorf("ParseOnlineMeetingProvider(%q) = %v, %v", wire, parsed, ok)
		}
	}
	for _, wire := range []string{"", "unknown", "unknownFutureValue", "TeamsForBusiness", "teamsforbusiness", "teams"} {
		if _, ok := calendar.ParseOnlineMeetingProvider(wire); ok {
			t.Errorf("ParseOnlineMeetingProvider(%q) accepted", wire)
		}
	}
	var zero calendar.OnlineMeetingProvider
	if zero.Valid() || zero.WireValue() != "" {
		t.Error("the zero provider must be invalid")
	}
}

func TestOnlineMeetingSupport(t *testing.T) {
	t.Parallel()
	unsupported := calendar.UnsupportedOnlineMeetings()
	if _, ok := unsupported.DefaultProvider(); unsupported.Allowed() || ok {
		t.Error("unsupported meetings reported as allowed")
	}
	if (calendar.OnlineMeetingSupport{}).Allowed() {
		t.Error("the zero value must be unsupported")
	}
	allowed, err := calendar.AllowedOnlineMeetings(calendar.OnlineMeetingProviderSkypeForBusiness)
	if err != nil {
		t.Fatal(err)
	}
	if provider, ok := allowed.DefaultProvider(); !allowed.Allowed() || !ok ||
		provider != calendar.OnlineMeetingProviderSkypeForBusiness {
		t.Errorf("allowed = %v, default %v, %v", allowed.Allowed(), provider, ok)
	}
	if _, err := calendar.AllowedOnlineMeetings(0); !errors.Is(err, calendar.ErrInvalidOnlineMeetingProvider) {
		t.Errorf("AllowedOnlineMeetings(0) error = %v", err)
	}
	redacttest.AssertHides(t, allowed, "skypeForBusiness", "SkypeForBusiness")
}

func TestOnlineMeetingSettingMatchesAnEventsActualState(t *testing.T) {
	t.Parallel()
	on, err := calendar.EnableOnlineMeeting(calendar.OnlineMeetingProviderTeamsForBusiness)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name    string
		setting calendar.OnlineMeetingSetting
		online  bool
		want    bool
	}{
		{"unspecified matches offline", calendar.OnlineMeetingSetting{}, false, true},
		{"unspecified matches online", calendar.OnlineMeetingSetting{}, true, true},
		{"off matches offline", calendar.DisableOnlineMeeting(), false, true},
		{"off rejects online", calendar.DisableOnlineMeeting(), true, false},
		{"on rejects offline", on, false, false},
		{"on matches online", on, true, true},
	}
	for _, tc := range cases {
		if got := tc.setting.Matches(tc.online); got != tc.want {
			t.Errorf("%s: Matches() = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestOnlineMeetingSettingKindsAndValidation(t *testing.T) {
	t.Parallel()
	var unspecified calendar.OnlineMeetingSetting
	if unspecified.Kind() != calendar.OnlineMeetingUnspecified || unspecified.IsSpecified() {
		t.Errorf("zero value = %v", unspecified.Kind())
	}
	off := calendar.DisableOnlineMeeting()
	if _, ok := off.Provider(); off.Kind() != calendar.OnlineMeetingOff || !off.IsSpecified() || ok {
		t.Errorf("DisableOnlineMeeting() = %v", off.Kind())
	}
	on, err := calendar.EnableOnlineMeeting(calendar.OnlineMeetingProviderSkypeForConsumer)
	if err != nil {
		t.Fatal(err)
	}
	if provider, ok := on.Provider(); on.Kind() != calendar.OnlineMeetingOn || !on.IsSpecified() || !ok ||
		provider != calendar.OnlineMeetingProviderSkypeForConsumer {
		t.Errorf("EnableOnlineMeeting() = %v, %v, %v", on.Kind(), provider, ok)
	}
	if _, err := calendar.EnableOnlineMeeting(calendar.OnlineMeetingProvider(99)); !errors.Is(err, calendar.ErrInvalidOnlineMeetingProvider) {
		t.Errorf("EnableOnlineMeeting(99) error = %v", err)
	}
	redacttest.AssertHides(t, on, "skypeForConsumer", "SkypeForConsumer")
}
