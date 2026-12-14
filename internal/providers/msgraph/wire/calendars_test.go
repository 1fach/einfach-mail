package wire_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"einfach-mail/internal/domain/calendar"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/msgraph/transport"
	"einfach-mail/internal/providers/msgraph/wire"
)

func listCalendarsFrom(t *testing.T, handler http.HandlerFunc) ([]calendar.Calendar, error) {
	t.Helper()
	_, api := newWireTLSFixture(t, handler)
	accID, err := shared.NewAccountID("acc-1")
	if err != nil {
		t.Fatal(err)
	}
	return api.ListCalendars(context.Background(), accID, syntheticToken(t))
}

func serveBody(body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(body)) }
}

func TestAPI_ListCalendarsOrdersPrimaryFirstThenByName(t *testing.T) {
	t.Parallel()
	var requested atomic.Value
	cals, err := listCalendarsFrom(t, func(w http.ResponseWriter, r *http.Request) {
		requested.Store(r.URL.Path + "?" + r.URL.RawQuery)
		_, _ = w.Write([]byte(`{"value":[
			{"id":"cal-b","name":"beta","color":"lightGreen","canEdit":true},
			{"id":"cal-main","name":"Calendar","color":"lightBlue","isDefaultCalendar":true,"canEdit":true},
			{"id":"cal-a","name":"Alpha","color":"auto","hexColor":"#ff0000","canEdit":false}
		]}`))
	})
	if err != nil {
		t.Fatalf("ListCalendars: %v", err)
	}
	if got := requested.Load().(string); !strings.HasPrefix(got, "/v1.0/me/calendars?") {
		t.Fatalf("request = %q, want the v1.0 calendar list", got)
	}
	if len(cals) != 3 {
		t.Fatalf("calendars = %d, want 3", len(cals))
	}
	want := []struct {
		id      string
		primary bool
		canEdit bool
		color   calendar.CalendarColor
		order   int
	}{
		{"cal-main", true, true, calendar.CalendarColorLightBlue, 0},
		{"cal-a", false, false, calendar.CalendarColorLightRed, 1},
		{"cal-b", false, true, calendar.CalendarColorLightGreen, 2},
	}
	for i, w := range want {
		c := cals[i]
		if c.ID().Value() != w.id || c.IsPrimary() != w.primary || c.CanEdit() != w.canEdit ||
			c.Color() != w.color || c.SortOrder() != w.order || !c.Visible() {
			t.Errorf("calendar %d = (%s primary=%v edit=%v color=%v order=%d visible=%v), want %+v",
				i, c.ID().Value(), c.IsPrimary(), c.CanEdit(), c.Color(), c.SortOrder(), c.Visible(), w)
		}
	}
}

func TestAPI_ListCalendarsFailsClosedOnUntrustedFields(t *testing.T) {
	t.Parallel()
	cals, err := listCalendarsFrom(t, serveBody(`{"value":[
		{"id":"p","name":"Main","isDefaultCalendar":true,"canEdit":"true"},
		{"id":"s1","name":"Quoted edit","canEdit":"true"},
		{"id":"s2","name":"Numeric edit","canEdit":1},
		{"id":"s3","name":"Null edit","canEdit":null},
		{"id":"s4","name":"Bad hex","hexColor":"#12345","color":"nonsense"},
		{"id":"s5","name":"Padded hex","hexColor":" #ff0000"},
		{"id":"s6","name":"Preset wins","color":"LIGHTTEAL","hexColor":"#ff0000"},
		{"id":"s7","name":"Default not true","isDefaultCalendar":"true"}
	]}`))
	if err != nil {
		t.Fatalf("ListCalendars: %v", err)
	}
	if len(cals) != 8 {
		t.Fatalf("calendars = %d, want 8", len(cals))
	}
	for _, c := range cals {
		if c.CanEdit() {
			t.Errorf("%s canEdit = true; only the JSON literal true grants it", c.ID().Value())
		}
		if c.ID().Value() != "p" && c.IsPrimary() {
			t.Errorf("%s became primary from a non-literal isDefaultCalendar", c.ID().Value())
		}
	}
	colors := map[string]calendar.CalendarColor{}
	for _, c := range cals {
		colors[c.ID().Value()] = c.Color()
	}
	if colors["s4"] != calendar.CalendarColorAuto || colors["s5"] != calendar.CalendarColorAuto {
		t.Errorf("invalid hex colors = (%v, %v), want auto", colors["s4"], colors["s5"])
	}
	if colors["s6"] != calendar.CalendarColorLightTeal {
		t.Errorf("explicit preset = %v, want lightTeal over the hex", colors["s6"])
	}
}

func TestAPI_ListCalendarsSkipsBadAndRepeatedEntries(t *testing.T) {
	t.Parallel()
	cals, err := listCalendarsFrom(t, serveBody(`{"value":[
		{"id":"p","name":"Main","isDefaultCalendar":true},
		{"id":"p","name":"Repeat of main"},
		{"id":"","name":"No id"},
		{"id":"x","name":""},
		{"id":7,"name":"Numeric id"},
		{"id":"ok","name":"Kept"}
	]}`))
	if err != nil {
		t.Fatalf("ListCalendars: %v", err)
	}
	if len(cals) != 2 || cals[0].ID().Value() != "p" || cals[0].Name() != "Main" || cals[1].ID().Value() != "ok" {
		t.Fatalf("calendars = %v, want only the first main and ok", cals)
	}
}

func TestAPI_ListCalendarsRejectsASecondDefault(t *testing.T) {
	t.Parallel()
	_, err := listCalendarsFrom(t, serveBody(`{"value":[
		{"id":"a","name":"A","isDefaultCalendar":true},
		{"id":"b","name":"B","isDefaultCalendar":true}
	]}`))
	if !errors.Is(err, transport.ErrInvalidResponse) {
		t.Fatalf("err = %v, want ErrInvalidResponse", err)
	}
}

func TestAPI_ListCalendarsWithoutADefaultKeepsSecondaries(t *testing.T) {
	t.Parallel()
	cals, err := listCalendarsFrom(t, serveBody(`{"value":[{"id":"a","name":"A"}]}`))
	if err != nil {
		t.Fatalf("ListCalendars: %v", err)
	}
	if len(cals) != 1 || cals[0].IsPrimary() {
		t.Fatalf("calendars = %v, want one secondary", cals)
	}
}

func TestAPI_ListCalendarsFollowsPagesOnTheGraphOrigin(t *testing.T) {
	t.Parallel()
	var srvURL string
	handler := func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("page") == "2" {
			_, _ = w.Write([]byte(`{"value":[{"id":"two","name":"Two"}]}`))
			return
		}
		_, _ = fmt.Fprintf(w, `{"value":[{"id":"one","name":"One"}],"@odata.nextLink":%q}`,
			srvURL+"/v1.0/me/calendars?page=2")
	}
	srv, api := newWireTLSFixture(t, http.HandlerFunc(handler))
	srvURL = srv.URL
	accID, _ := shared.NewAccountID("acc-1")
	cals, err := api.ListCalendars(context.Background(), accID, syntheticToken(t))
	if err != nil || len(cals) != 2 {
		t.Fatalf("ListCalendars = (%d, %v), want 2 calendars over two pages", len(cals), err)
	}
}

func TestAPI_ListCalendarsRejectsUnsafeAndRepeatedLinks(t *testing.T) {
	t.Parallel()
	t.Run("foreign origin", func(t *testing.T) {
		t.Parallel()
		_, err := listCalendarsFrom(t, serveBody(`{"value":[],"@odata.nextLink":"https://other.example.test/v1.0/me/calendars?x=1"}`))
		if !errors.Is(err, transport.ErrUnsafeLink) {
			t.Fatalf("err = %v, want ErrUnsafeLink", err)
		}
	})
	t.Run("repeated link", func(t *testing.T) {
		t.Parallel()
		var srvURL string
		srv, api := newWireTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = fmt.Fprintf(w, `{"value":[],"@odata.nextLink":%q}`, srvURL+"/v1.0/me/calendars?loop=1")
		}))
		srvURL = srv.URL
		accID, _ := shared.NewAccountID("acc-1")
		_, err := api.ListCalendars(context.Background(), accID, syntheticToken(t))
		if !errors.Is(err, transport.ErrUnsafeLink) {
			t.Fatalf("a self-referencing page chain: err = %v, want ErrUnsafeLink", err)
		}
	})
}

func TestAPI_ListCalendarsBoundsPagesAndCount(t *testing.T) {
	t.Parallel()
	t.Run("page limit", func(t *testing.T) {
		t.Parallel()
		var srvURL string
		var n atomic.Int32
		srv, api := newWireTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = fmt.Fprintf(w, `{"value":[],"@odata.nextLink":%q}`, fmt.Sprintf("%s/v1.0/me/calendars?p=%d", srvURL, n.Add(1)))
		}))
		srvURL = srv.URL
		accID, _ := shared.NewAccountID("acc-1")
		_, err := api.ListCalendars(context.Background(), accID, syntheticToken(t))
		if !errors.Is(err, transport.ErrPaginationLimitExceeded) {
			t.Fatalf("err = %v, want ErrPaginationLimitExceeded", err)
		}
		if wire.MaxCalendarListPages != 10 {
			t.Fatalf("MaxCalendarListPages = %d, want the documented 10", wire.MaxCalendarListPages)
		}
		if got := int(n.Load()); got > wire.MaxCalendarListPages {
			t.Fatalf("fetched %d pages, limit %d", got+1, wire.MaxCalendarListPages)
		}
	})
	t.Run("calendar count", func(t *testing.T) {
		t.Parallel()
		var b strings.Builder
		b.WriteString(`{"value":[`)
		for i := 0; i <= calendar.MaxCalendars; i++ {
			if i > 0 {
				b.WriteString(",")
			}
			fmt.Fprintf(&b, `{"id":"c-%d","name":"Cal %d"}`, i, i)
		}
		b.WriteString(`]}`)
		_, err := listCalendarsFrom(t, serveBody(b.String()))
		if !errors.Is(err, transport.ErrPaginationLimitExceeded) {
			t.Fatalf("err = %v, want ErrPaginationLimitExceeded", err)
		}
	})
	t.Run("exactly the maximum is accepted", func(t *testing.T) {
		t.Parallel()
		var b strings.Builder
		b.WriteString(`{"value":[`)
		for i := 0; i < calendar.MaxCalendars; i++ {
			if i > 0 {
				b.WriteString(",")
			}
			fmt.Fprintf(&b, `{"id":"c-%d","name":"Cal %d"}`, i, i)
		}
		b.WriteString(`]}`)
		cals, err := listCalendarsFrom(t, serveBody(b.String()))
		if err != nil || len(cals) != calendar.MaxCalendars {
			t.Fatalf("ListCalendars = (%d, %v), want %d", len(cals), err, calendar.MaxCalendars)
		}
	})
}

func TestWireCalendarRedactsEveryFormatting(t *testing.T) {
	t.Parallel()
	w := wire.WireCalendar{}
	if err := jsonUnmarshalWireCalendar(&w, `{"id":"secret-id","name":"Secret Name","hexColor":"#aabbcc"}`); err != nil {
		t.Fatal(err)
	}
	for _, rendered := range []string{
		w.String(), fmt.Sprintf("%v", w), fmt.Sprintf("%+v", w), fmt.Sprintf("%#v", w), fmt.Sprintf("%s", w),
		fmt.Sprintf("%v", &w), fmt.Sprintf("%v", []wire.WireCalendar{w}),
	} {
		for _, secret := range []string{"secret-id", "Secret Name", "aabbcc"} {
			if strings.Contains(rendered, secret) {
				t.Fatalf("formatting leaked %q: %q", secret, rendered)
			}
		}
	}
}

func jsonUnmarshalWireCalendar(dst *wire.WireCalendar, raw string) error {
	return json.Unmarshal([]byte(raw), dst)
}

func TestAPI_ListCalendarsOrdersSecondariesByNameThenID(t *testing.T) {
	t.Parallel()
	cals, err := listCalendarsFrom(t, serveBody(`{"value":[
		{"id":"z","name":"Beta"},
		{"id":"d2","name":"Same"},
		{"id":"d1","name":"Same"},
		{"id":"a","name":"alpha"},
		{"id":"main","name":"Zed","isDefaultCalendar":true}
	]}`))
	if err != nil {
		t.Fatalf("ListCalendars: %v", err)
	}
	var got []string
	for i, c := range cals {
		got = append(got, c.ID().Value())
		if c.SortOrder() != i {
			t.Errorf("calendar %q SortOrder = %d, want %d", c.ID().Value(), c.SortOrder(), i)
		}
	}
	if want := "main,a,z,d1,d2"; strings.Join(got, ",") != want {
		t.Fatalf("order = %v, want %s (primary, then names case-insensitively, then ids)", got, want)
	}
}

func TestAPI_CalendarDeltaResetLinkMustNameTheViewsCalendar(t *testing.T) {
	t.Parallel()
	team := calendar.NewViewReference(sampleCalendarView(t).AccountID(), sampleCalendarView(t).Range())
	id, err := calendar.NewCalendarID("team")
	if err != nil {
		t.Fatal(err)
	}
	team = team.ForCalendar(id)
	for name, tc := range map[string]struct {
		path string
		ok   bool
	}{
		"own calendar":     {"/v1.0/me/calendars/team/calendarView/delta", true},
		"own odata key":    {"/v1.0/me/calendars('team')/calendarView/delta", true},
		"other odata key":  {"/v1.0/me/calendars('other')/calendarView/delta", false},
		"primary calendar": {"/v1.0/me/calendarView/delta", false},
		"other calendar":   {"/v1.0/me/calendars/other/calendarView/delta", false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			srv, api := newWireTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Location", "https://"+r.Host+tc.path+"?startDateTime=2030-01-07T00%3A00%3A00Z&endDateTime=2030-01-14T00%3A00%3A00Z&$deltatoken=")
				w.WriteHeader(http.StatusGone)
			}))
			cursor := calendar.NewDeltaLink(srv.URL + "/v1.0/me/calendars/team/calendarView/delta?$deltatoken=t1")
			res, err := api.CalendarDeltaPage(context.Background(), team, wire.ContinueCalendarDeltaRequest(cursor), syntheticToken(t))
			switch {
			case tc.ok && (err != nil || !res.IsReset || !res.ResetLink.IsSome()):
				t.Fatalf("CalendarDeltaPage 410 = (%+v, %v), want a reset with its link", res, err)
			case !tc.ok && !errors.Is(err, transport.ErrUnsafeLink):
				t.Fatalf("CalendarDeltaPage 410 err = %v, want ErrUnsafeLink", err)
			}
		})
	}
}

func TestAPI_SecondaryCalendarDeltaFollowsGraphODataKeyLinks(t *testing.T) {
	t.Parallel()
	const keyPath = "/v1.0/me/calendars('cal-team')/calendarView/delta"
	view := sampleCalendarView(t)
	id, err := calendar.NewCalendarID("cal-team")
	if err != nil {
		t.Fatal(err)
	}
	view = view.ForCalendar(id)

	var paths []string
	srv, api := newWireTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path+"?"+r.URL.Query().Encode())
		switch {
		case r.URL.Path == "/v1.0/me/calendars/cal-team/calendarView/delta":
			_, _ = w.Write([]byte(`{"value":[],"@odata.nextLink":"https://` + r.Host + keyPath + `?$skiptoken=s1"}`))
		case r.URL.Path == keyPath && r.URL.Query().Get("$skiptoken") == "s1":
			_, _ = w.Write([]byte(`{"value":[],"@odata.deltaLink":"https://` + r.Host + keyPath + `?$deltatoken=d1"}`))
		case r.URL.Path == keyPath && r.URL.Query().Get("$deltatoken") == "d1":
			_, _ = w.Write([]byte(`{"value":[],"@odata.deltaLink":"https://` + r.Host + keyPath + `?$deltatoken=d2"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	_ = srv

	tok := syntheticToken(t)
	ctx := context.Background()
	first, err := api.CalendarDeltaPage(ctx, view, wire.InitialCalendarDeltaRequest(), tok)
	if err != nil || first.Page.Progress().IsComplete() {
		t.Fatalf("initial page = (%+v, %v), want a next link", first, err)
	}
	second, err := api.CalendarDeltaPage(ctx, view, wire.ContinueCalendarDeltaRequest(first.Page.Progress().Link()), tok)
	if err != nil || !second.Page.Progress().IsComplete() {
		t.Fatalf("OData next link page = (%+v, %v), want a delta link", second, err)
	}
	third, err := api.CalendarDeltaPage(ctx, view, wire.ContinueCalendarDeltaRequest(second.Page.Progress().Link()), tok)
	if err != nil || !third.Page.Progress().IsComplete() {
		t.Fatalf("OData delta link page = (%+v, %v), want a delta link", third, err)
	}
	if len(paths) != 3 {
		t.Fatalf("requests = %v, want 3", paths)
	}
}

func TestAPI_SecondaryCalendarDeltaRejectsODataKeyLinkOfAnotherCalendar(t *testing.T) {
	t.Parallel()
	view := sampleCalendarView(t)
	id, err := calendar.NewCalendarID("cal-team")
	if err != nil {
		t.Fatal(err)
	}
	view = view.ForCalendar(id)
	_, api := newWireTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"value":[],"@odata.deltaLink":"https://` + r.Host + `/v1.0/me/calendars('other')/calendarView/delta?$deltatoken=d1"}`))
	}))
	_, err = api.CalendarDeltaPage(context.Background(), view, wire.InitialCalendarDeltaRequest(), syntheticToken(t))
	if !errors.Is(err, transport.ErrUnsafeLink) {
		t.Fatalf("CalendarDeltaPage err = %v, want ErrUnsafeLink", err)
	}
}
