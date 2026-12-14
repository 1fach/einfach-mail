package transport_test

import (
	"errors"
	"strings"
	"testing"

	"einfach-mail/internal/domain/calendar"
	"einfach-mail/internal/providers/msgraph/transport"
)

func secondaryTestView(t *testing.T, id string) calendar.ViewReference {
	t.Helper()
	calendarID, err := calendar.NewCalendarID(id)
	if err != nil {
		t.Fatal(err)
	}
	return mustCalendarView(t).ForCalendar(calendarID)
}

func TestAuthority_CalendarsURLUsesV1AndTheFixedSelect(t *testing.T) {
	t.Parallel()
	got, err := mustProdAuthority(t).CalendarsURL()
	if err != nil {
		t.Fatal(err)
	}
	want := "https://graph.microsoft.com/v1.0/me/calendars?$select=id%2Cname%2Ccolor%2ChexColor%2CisDefaultCalendar%2CcanEdit&$top=100"
	if got.Raw() != want {
		t.Fatalf("CalendarsURL() = %q, want %q", got.Raw(), want)
	}
	if strings.Contains(got.Raw(), "/beta/") {
		t.Fatal("calendar discovery must stay on /v1.0/")
	}
}

func TestAuthority_CalendarViewDeltaURLNamesTheViewsCalendar(t *testing.T) {
	t.Parallel()
	prod := mustProdAuthority(t)
	const query = "?startDateTime=2030-01-07T00%3A00%3A00Z&endDateTime=2030-01-14T00%3A00%3A00Z"
	primary, err := prod.CalendarViewDeltaURL(mustCalendarView(t))
	if err != nil || primary.Raw() != "https://graph.microsoft.com/v1.0/me/calendarView/delta"+query {
		t.Fatalf("primary = (%q, %v)", primary.Raw(), err)
	}
	secondary, err := prod.CalendarViewDeltaURL(secondaryTestView(t, "AAMk-id=+ 1"))
	if err != nil {
		t.Fatal(err)
	}
	if want := "https://graph.microsoft.com/v1.0/me/calendars/AAMk-id=+%201/calendarView/delta" + query; secondary.Raw() != want {
		t.Fatalf("secondary = %q, want %q", secondary.Raw(), want)
	}
	for _, bad := range []string{".", "..", "a\\b", "a/b"} {
		id, err := calendar.NewCalendarID(bad)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := prod.CalendarViewDeltaURL(mustCalendarView(t).ForCalendar(id)); !errors.Is(err, transport.ErrInvalidRecord) {
			t.Errorf("CalendarViewDeltaURL(%q) = %v, want ErrInvalidRecord", bad, err)
		}
	}
}

func TestAuthority_CalendarDeltaLinksStayOnTheViewsCalendar(t *testing.T) {
	t.Parallel()
	prod := mustProdAuthority(t)
	primary, team, spaced := mustCalendarView(t), secondaryTestView(t, "cal+team="), secondaryTestView(t, "AAMk id")
	quoted := secondaryTestView(t, "cal'1")
	const (
		base      = "https://graph.microsoft.com/v1.0/"
		primaryP  = base + "me/calendarView/delta"
		teamP     = base + "me/calendars/cal+team=/calendarView/delta"
		teamEnc   = base + "me/calendars/cal%2Bteam%3D/calendarView/delta"
		otherTeam = base + "me/calendars/other/calendarView/delta"
		teamKey   = base + "me/calendars('cal+team=')/calendarView/delta"
		teamKeyEn = base + "me/calendars(%27cal%2Bteam%3D%27)/calendarView/delta"
	)
	for _, tc := range []struct {
		name string
		view calendar.ViewReference
		link string
		ok   bool
	}{
		{"primary cursor", primary, primaryP + "?$deltatoken=abc", true},
		{"secondary cursor", team, teamP + "?$deltatoken=abc", true},
		{"secondary cursor escaped differently", team, teamEnc + "?$skiptoken=abc", true},
		{"secondary cursor of an id needing escapes", spaced, base + "me/calendars/AAMk%20id/calendarView/delta?$skiptoken=abc", true},
		{"odata key cursor", team, teamKey + "?$deltatoken=abc", true},
		{"odata key cursor percent-encoded", team, teamKeyEn + "?$deltatoken=abc", true},
		{"odata key cursor of an id needing escapes", spaced, base + "me/calendars('AAMk%20id')/calendarView/delta?$skiptoken=abc", true},
		{"odata key cursor doubles a quote in the id", quoted, base + "me/calendars('cal''1')/calendarView/delta?$deltatoken=abc", true},
		{"odata key of another calendar", team, base + "me/calendars('other')/calendarView/delta?$deltatoken=abc", false},
		{"odata key with an undoubled quote", quoted, base + "me/calendars('cal'1')/calendarView/delta?$deltatoken=abc", false},
		{"unquoted odata key", team, base + "me/calendars(cal+team=)/calendarView/delta?$deltatoken=abc", false},
		{"odata key missing the closing quote", team, base + "me/calendars('cal+team=)/calendarView/delta?$deltatoken=abc", false},
		{"odata key missing the opening quote", team, base + "me/calendars(cal+team=')/calendarView/delta?$deltatoken=abc", false},
		{"odata key for the primary view", primary, teamKey + "?$deltatoken=abc", false},
		{"empty odata key for the primary view", primary, base + "me/calendars('')/calendarView/delta?$deltatoken=abc", false},
		{"primary cursor for a secondary view", team, primaryP + "?$deltatoken=abc", false},
		{"secondary cursor for the primary view", primary, teamP + "?$deltatoken=abc", false},
		{"another calendar's cursor", team, otherTeam + "?$deltatoken=abc", false},
		{"no query", team, teamP, false},
		{"foreign origin", team, "https://example.test/v1.0/me/calendars/cal+team=/calendarView/delta?$deltatoken=x", false},
		{"events delta path", primary, base + "me/events/delta?$deltatoken=abc", false},
	} {
		got, err := prod.CalendarDeltaContinuationURL(tc.view, tc.link)
		if tc.ok && (err != nil || got.Raw() != tc.link) {
			t.Errorf("%s: (%q, %v), want accepted", tc.name, got.Raw(), err)
		}
		if !tc.ok && !errors.Is(err, transport.ErrUnsafeLink) {
			t.Errorf("%s: err = %v, want ErrUnsafeLink", tc.name, err)
		}
	}
	oversized := primaryP + "?$deltatoken=" + strings.Repeat("x", transport.MaxCalendarDeltaURLBytes)
	if _, err := prod.CalendarDeltaContinuationURL(primary, oversized); !errors.Is(err, transport.ErrResponseTooLarge) {
		t.Fatalf("oversized link err = %v, want ErrResponseTooLarge", err)
	}

	const rng = "?startDateTime=2030-01-07T00%3A00%3A00Z&endDateTime=2030-01-14T00%3A00%3A00Z&$deltatoken="
	if got, err := prod.CalendarDeltaResetLink(team, teamP+rng); err != nil || got.Raw() != teamP+rng {
		t.Fatalf("secondary reset link = (%q, %v)", got.Raw(), err)
	}
	if got, err := prod.CalendarDeltaResetLink(team, teamKey+rng); err != nil || got.Raw() != teamKey+rng {
		t.Fatalf("odata key reset link = (%q, %v)", got.Raw(), err)
	}
	for _, link := range []string{primaryP + rng, otherTeam + rng, base + "me/calendars('other')/calendarView/delta" + rng} {
		if _, err := prod.CalendarDeltaResetLink(team, link); !errors.Is(err, transport.ErrUnsafeLink) {
			t.Errorf("reset link %q for the secondary view: %v, want ErrUnsafeLink", link, err)
		}
	}
	for _, link := range []string{teamP + rng, teamKey + rng} {
		if _, err := prod.CalendarDeltaResetLink(primary, link); !errors.Is(err, transport.ErrUnsafeLink) {
			t.Errorf("secondary reset link %q for the primary view: %v, want ErrUnsafeLink", link, err)
		}
	}
}
