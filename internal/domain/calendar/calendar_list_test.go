package calendar_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"einfach-mail/internal/domain/calendar"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/domain/shared/redacttest"
)

func calendarID(t *testing.T, value string) calendar.CalendarID {
	t.Helper()
	id, err := calendar.NewCalendarID(value)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func newCalendar(t *testing.T, in calendar.CalendarInput) calendar.Calendar {
	t.Helper()
	if in.AccountID == (shared.AccountID{}) {
		in.AccountID = accountID(t, "acct-1")
	}
	if in.Name == "" {
		in.Name = "Team"
	}
	value, err := calendar.NewCalendar(in)
	if err != nil {
		t.Fatal(err)
	}
	return value
}

func TestNewCalendarIDValidatesAndKeepsValueVerbatim(t *testing.T) {
	for name, tc := range map[string]struct {
		value string
		ok    bool
	}{
		"plain":            {"cal-1", true},
		"verbatim padding": {" cal 1 ", true},
		"max length":       {strings.Repeat("a", calendar.MaxCalendarIDBytes), true},
		"too long":         {strings.Repeat("a", calendar.MaxCalendarIDBytes+1), false},
		"empty":            {"", false},
		"newline":          {"a\nb", false},
		"nul":              {"a\x00b", false},
		"delete":           {"a\x7fb", false},
		"unit separator":   {"a\x1fb", false},
		"space is allowed": {"a b", true},
		"unicode":          {"日本", true},
	} {
		t.Run(name, func(t *testing.T) {
			id, err := calendar.NewCalendarID(tc.value)
			if tc.ok {
				if err != nil || id.Value() != tc.value {
					t.Fatalf("NewCalendarID(%q) = %q, %v", tc.value, id.Value(), err)
				}
				return
			}
			if !errors.Is(err, calendar.ErrInvalidCalendarID) {
				t.Fatalf("NewCalendarID(%q) error = %v", tc.value, err)
			}
		})
	}
}

func TestCalendarValuesHideTheirIdentityAndName(t *testing.T) {
	id := calendarID(t, "secret-calendar-id")
	cal := newCalendar(t, calendar.CalendarInput{ID: id, Name: "Secret Name", Color: calendar.CalendarColorLightRed})
	redacttest.AssertHides(t, id, "secret-calendar-id")
	redacttest.AssertHides(t, cal, "secret-calendar-id", "Secret Name")
	if got := redacttest.Format(id); !strings.HasPrefix(got, "CalendarID(<redacted>)") {
		t.Fatalf("CalendarID format = %q", got)
	}
	if got := cal.String(); !strings.Contains(got, "color=lightRed") {
		t.Fatalf("Calendar string = %q", got)
	}
}

func TestCalendarColorNamesRoundTripAndThemeIndexes(t *testing.T) {
	want := []struct {
		name  string
		color calendar.CalendarColor
		index int
	}{
		{"auto", calendar.CalendarColorAuto, -1},
		{"lightBlue", calendar.CalendarColorLightBlue, 0},
		{"lightGreen", calendar.CalendarColorLightGreen, 1},
		{"lightOrange", calendar.CalendarColorLightOrange, 2},
		{"lightGray", calendar.CalendarColorLightGray, 3},
		{"lightYellow", calendar.CalendarColorLightYellow, 4},
		{"lightTeal", calendar.CalendarColorLightTeal, 5},
		{"lightPink", calendar.CalendarColorLightPink, 6},
		{"lightBrown", calendar.CalendarColorLightBrown, 7},
		{"lightRed", calendar.CalendarColorLightRed, 8},
	}
	for _, tc := range want {
		if tc.color.String() != tc.name || tc.color.ThemeIndex() != tc.index || !tc.color.Valid() {
			t.Errorf("%s: String=%q ThemeIndex=%d Valid=%t", tc.name, tc.color, tc.color.ThemeIndex(), tc.color.Valid())
		}
		for _, raw := range []string{tc.name, strings.ToUpper(tc.name), strings.ToLower(tc.name)} {
			if got, ok := calendar.ParseCalendarColor(raw); !ok || got != tc.color {
				t.Errorf("ParseCalendarColor(%q) = %v, %t", raw, got, ok)
			}
		}
	}
	for _, raw := range []string{"maxColor", "", " lightBlue", "lightBlue ", "blue", "lightBlue\n"} {
		if got, ok := calendar.ParseCalendarColor(raw); ok {
			t.Errorf("ParseCalendarColor(%q) = %v, true", raw, got)
		}
	}
	for _, invalid := range []calendar.CalendarColor{-1, 10, 99} {
		if invalid.Valid() || invalid.ThemeIndex() != -1 || invalid.String() != "invalid" {
			t.Errorf("color %d: Valid=%t ThemeIndex=%d String=%q", int(invalid), invalid.Valid(), invalid.ThemeIndex(), invalid)
		}
	}
}

func TestCalendarColorFromHexMapsToTheNearestToken(t *testing.T) {
	for raw, want := range map[string]calendar.CalendarColor{
		"#0078D4": calendar.CalendarColorLightBlue,
		"#0078d4": calendar.CalendarColorLightBlue,
		"#107C10": calendar.CalendarColorLightGreen,
		"#FF8C00": calendar.CalendarColorLightOrange,
		"#8A8886": calendar.CalendarColorLightGray,
		"#808080": calendar.CalendarColorLightGray,
		"#000000": calendar.CalendarColorLightGray,
		"#FFFFFF": calendar.CalendarColorLightGray,
		"#FFF100": calendar.CalendarColorLightYellow,
		"#00B7C3": calendar.CalendarColorLightTeal,
		"#E3008C": calendar.CalendarColorLightPink,
		"#8764B8": calendar.CalendarColorLightPink,
		"#8E562E": calendar.CalendarColorLightBrown,
		"#E81123": calendar.CalendarColorLightRed,
		"#F01010": calendar.CalendarColorLightRed,
		"#7A7574": calendar.CalendarColorLightGray,
		"#050505": calendar.CalendarColorLightGray,
		"#FAFAFF": calendar.CalendarColorLightGray,
		"#0D0D0F": calendar.CalendarColorLightGray,
	} {
		got, ok := calendar.CalendarColorFromHex(raw)
		if !ok || got != want {
			t.Errorf("CalendarColorFromHex(%q) = %v, %t; want %v", raw, got, ok, want)
		}
	}
	for _, raw := range []string{"", "#FFF", "#FFFFFFFF", " #0078D4", "#0078D4 ", "0078D4X", "0078D40", "#00G8D4", "#0078D", "red", "#-078D4"} {
		if got, ok := calendar.CalendarColorFromHex(raw); ok {
			t.Errorf("CalendarColorFromHex(%q) = %v, true", raw, got)
		}
	}
}

func TestNewCalendarSanitizesAndValidates(t *testing.T) {
	acct := accountID(t, "acct-1")
	id := calendarID(t, "c1")
	cal, err := calendar.NewCalendar(calendar.CalendarInput{
		AccountID: acct, ID: id, Name: "  Team‮\n  Releases\x00 ", Color: calendar.CalendarColorLightGreen,
		IsPrimary: false, CanEdit: true, Visible: true, SortOrder: 3,
	})
	if err != nil {
		t.Fatal(err)
	}
	if cal.Name() != "Team Releases" || cal.AccountID() != acct || cal.ID() != id ||
		cal.Color() != calendar.CalendarColorLightGreen || cal.IsPrimary() || !cal.CanEdit() || !cal.Visible() || cal.SortOrder() != 3 {
		t.Fatalf("unexpected calendar %+v name=%q", cal, cal.Name())
	}
	if hidden := cal.WithVisible(false); hidden.Visible() || !cal.Visible() {
		t.Fatalf("WithVisible must copy: hidden=%t original=%t", hidden.Visible(), cal.Visible())
	}

	valid := calendar.CalendarInput{AccountID: acct, ID: id, Name: "ok"}
	long := valid
	long.Name = strings.Repeat("é", calendar.MaxCalendarNameRunes+1)
	atCap := valid
	atCap.Name = strings.Repeat("é", calendar.MaxCalendarNameRunes)
	for name, tc := range map[string]struct {
		mutate func(*calendar.CalendarInput)
		want   error
	}{
		"empty account":    {func(in *calendar.CalendarInput) { in.AccountID = shared.AccountID{} }, shared.ErrEmptyIdentifier},
		"empty id":         {func(in *calendar.CalendarInput) { in.ID = calendar.CalendarID{} }, calendar.ErrInvalidCalendarID},
		"empty name":       {func(in *calendar.CalendarInput) { in.Name = " \t " }, calendar.ErrInvalidCalendarName},
		"control only":     {func(in *calendar.CalendarInput) { in.Name = "\x00‮" }, calendar.ErrInvalidCalendarName},
		"too long":         {func(in *calendar.CalendarInput) { in.Name = long.Name }, calendar.ErrInvalidCalendarName},
		"invalid color":    {func(in *calendar.CalendarInput) { in.Color = calendar.CalendarColor(42) }, calendar.ErrInvalidCalendarColor},
		"negative color":   {func(in *calendar.CalendarInput) { in.Color = calendar.CalendarColor(-1) }, calendar.ErrInvalidCalendarColor},
		"negative ordinal": {func(in *calendar.CalendarInput) { in.SortOrder = -1 }, nil},
	} {
		t.Run(name, func(t *testing.T) {
			in := valid
			tc.mutate(&in)
			_, err := calendar.NewCalendar(in)
			if err == nil || (tc.want != nil && !errors.Is(err, tc.want)) {
				t.Fatalf("NewCalendar error = %v, want %v", err, tc.want)
			}
		})
	}
	if _, err := calendar.NewCalendar(atCap); err != nil {
		t.Fatalf("name at the cap rejected: %v", err)
	}
}

func TestEffectiveColor(t *testing.T) {
	primary := newCalendar(t, calendar.CalendarInput{ID: calendarID(t, "p"), IsPrimary: true})
	if primary.EffectiveColor() != calendar.CalendarColorAuto {
		t.Fatalf("primary auto = %v", primary.EffectiveColor())
	}
	explicit := newCalendar(t, calendar.CalendarInput{ID: calendarID(t, "p"), IsPrimary: true, Color: calendar.CalendarColorLightRed})
	if explicit.EffectiveColor() != calendar.CalendarColorLightRed {
		t.Fatalf("explicit = %v", explicit.EffectiveColor())
	}
	explicitSecondary := newCalendar(t, calendar.CalendarInput{ID: calendarID(t, "s"), Color: calendar.CalendarColorLightGray})
	if explicitSecondary.EffectiveColor() != calendar.CalendarColorLightGray {
		t.Fatalf("explicit secondary = %v", explicitSecondary.EffectiveColor())
	}
	seen := map[calendar.CalendarColor]bool{}
	for i := 0; i < 64; i++ {
		id := calendarID(t, "folder-"+string(rune('A'+i%26))+strings.Repeat("x", i))
		cal := newCalendar(t, calendar.CalendarInput{ID: id})
		got := cal.EffectiveColor()
		if got == calendar.CalendarColorAuto || got == calendar.CalendarColorLightGray || !got.Valid() {
			t.Fatalf("secondary auto color = %v", got)
		}
		if again := newCalendar(t, calendar.CalendarInput{ID: id}).EffectiveColor(); again != got {
			t.Fatalf("not deterministic: %v vs %v", got, again)
		}
		seen[got] = true
	}
	if len(seen) != 8 {
		t.Fatalf("secondary auto colors reached %d of 8 palette entries", len(seen))
	}
	// Pin one value so a changed hash or palette order is noticed.
	if got := newCalendar(t, calendar.CalendarInput{ID: calendarID(t, "a")}).EffectiveColor(); got != calendar.CalendarColorLightRed {
		t.Fatalf("FNV-1a of %q picked %v", "a", got)
	}
}

func TestValidateCalendarList(t *testing.T) {
	acct := accountID(t, "acct-1")
	other := accountID(t, "acct-2")
	a := newCalendar(t, calendar.CalendarInput{ID: calendarID(t, "a"), IsPrimary: true})
	b := newCalendar(t, calendar.CalendarInput{ID: calendarID(t, "b")})
	c := newCalendar(t, calendar.CalendarInput{ID: calendarID(t, "c"), IsPrimary: true})
	foreign := newCalendar(t, calendar.CalendarInput{AccountID: other, ID: calendarID(t, "f")})
	if err := calendar.ValidateCalendarList(acct, nil); err != nil {
		t.Fatalf("empty list: %v", err)
	}
	if err := calendar.ValidateCalendarList(acct, []calendar.Calendar{a, b}); err != nil {
		t.Fatalf("valid list: %v", err)
	}
	if err := calendar.ValidateCalendarList(acct, []calendar.Calendar{a, a}); !errors.Is(err, calendar.ErrDuplicateCalendarID) {
		t.Fatalf("duplicate: %v", err)
	}
	if err := calendar.ValidateCalendarList(acct, []calendar.Calendar{a, c}); !errors.Is(err, calendar.ErrMultiplePrimaryCalendars) {
		t.Fatalf("two primaries: %v", err)
	}
	if err := calendar.ValidateCalendarList(acct, []calendar.Calendar{a, foreign}); err == nil {
		t.Fatal("foreign account accepted")
	}
	many := make([]calendar.Calendar, 0, calendar.MaxCalendars+1)
	for i := 0; i <= calendar.MaxCalendars; i++ {
		many = append(many, newCalendar(t, calendar.CalendarInput{ID: calendarID(t, fmt.Sprintf("cal-%d", i))}))
	}
	if err := calendar.ValidateCalendarList(acct, many[:calendar.MaxCalendars]); err != nil {
		t.Fatalf("list at the cap: %v", err)
	}
	if err := calendar.ValidateCalendarList(acct, many); err == nil {
		t.Fatal("list over the cap accepted")
	}
}

func TestViewReferenceDistinguishesCalendars(t *testing.T) {
	primary := epochReference(t)
	if !primary.IsPrimaryCalendar() || primary.CalendarID().IsSome() {
		t.Fatal("NewViewReference must name the primary calendar")
	}
	one, two := calendarID(t, "one"), calendarID(t, "two")
	viewOne := primary.ForCalendar(one)
	if viewOne.IsPrimaryCalendar() || viewOne.Equal(primary) || primary.Equal(viewOne) {
		t.Fatal("secondary view equals primary view")
	}
	if got, ok := viewOne.CalendarID().Get(); !ok || got != one {
		t.Fatalf("CalendarID = %v, %t", got, ok)
	}
	if viewOne.Equal(primary.ForCalendar(two)) {
		t.Fatal("different secondary calendars compare equal")
	}
	built := calendar.NewCalendarViewReference(primary.AccountID(), one, primary.Range())
	if !built.Equal(viewOne) || !viewOne.Equal(built) {
		t.Fatal("NewCalendarViewReference differs from ForCalendar")
	}
	if !primary.IsPrimaryCalendar() {
		t.Fatal("ForCalendar mutated its receiver")
	}
	redacttest.AssertHides(t, viewOne, "one")
}
