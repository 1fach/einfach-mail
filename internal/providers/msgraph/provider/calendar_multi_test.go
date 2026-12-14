package provider_test

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
	"testing"

	"einfach-mail/internal/application/applicationtest"
	appcalendar "einfach-mail/internal/application/calendar"
	appshared "einfach-mail/internal/application/shared"
	domaincalendar "einfach-mail/internal/domain/calendar"
	"einfach-mail/internal/domain/shared"
)

func secondaryView(t *testing.T, accountID shared.AccountID, id string) domaincalendar.ViewReference {
	t.Helper()
	calendarID, err := domaincalendar.NewCalendarID(id)
	if err != nil {
		t.Fatal(err)
	}
	return applicationtest.View(accountID).ForCalendar(calendarID)
}

func TestProvider_ListCalendars(t *testing.T) {
	t.Parallel()
	var path atomic.Value
	p, accountID := connectWithMux(t, func(w http.ResponseWriter, r *http.Request) {
		path.Store(r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"value":[
			{"id":"cal-main","name":"Calendar","isDefaultCalendar":true,"canEdit":true,"color":"lightBlue"},
			{"id":"cal-team","name":"Team","canEdit":false,"hexColor":"#00ff00"}
		]}`))
	}, nil)
	cals, err := p.ListCalendars(context.Background(), accountID)
	if err != nil {
		t.Fatalf("ListCalendars: %v", err)
	}
	if path.Load() != "/v1.0/me/calendars" {
		t.Fatalf("path = %v, want /v1.0/me/calendars", path.Load())
	}
	if len(cals) != 2 || !cals[0].IsPrimary() || cals[1].ID().Value() != "cal-team" || cals[1].CanEdit() {
		t.Fatalf("calendars = %v", cals)
	}
	if cals[1].Color() != domaincalendar.CalendarColorLightGreen {
		t.Fatalf("hex color mapped to %v, want lightGreen", cals[1].Color())
	}
}

func TestProvider_SecondaryCalendarDeltaAndMissingCalendar(t *testing.T) {
	t.Parallel()
	var status atomic.Int32
	status.Store(http.StatusOK)
	var seen atomic.Value
	p, accountID := connectWithMux(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		seen.Store(r.URL.Path)
		if int(status.Load()) != http.StatusOK {
			w.WriteHeader(int(status.Load()))
			return
		}
		link := "https://" + r.Host + "/v1.0/me/calendars/cal-team/calendarView/delta?$deltatoken=t1"
		_, _ = w.Write([]byte(`{"value":[],"@odata.deltaLink":"` + link + `"}`))
	}, nil)
	view := secondaryView(t, accountID, "cal-team")
	resp, err := p.CalendarDeltaPage(context.Background(), view, shared.None[domaincalendar.DeltaLink]())
	if err != nil {
		t.Fatalf("CalendarDeltaPage: %v", err)
	}
	if _, _, ok := resp.Page(); !ok {
		t.Fatalf("response = %+v, want a page", resp)
	}
	if seen.Load() != "/v1.0/me/calendars/cal-team/calendarView/delta" {
		t.Fatalf("path = %v, want the secondary calendar's delta", seen.Load())
	}

	status.Store(http.StatusNotFound)
	if _, err := p.CalendarDeltaPage(context.Background(), view, shared.None[domaincalendar.DeltaLink]()); !errors.Is(err, appcalendar.ErrCalendarNotFound) {
		t.Fatalf("404 err = %v, want ErrCalendarNotFound", err)
	}
}

func TestProvider_SecondaryCalendarWritesFailClosedBeforeAnyRequest(t *testing.T) {
	t.Parallel()
	var requests atomic.Int32
	p, accountID := connectWithMux(t, func(http.ResponseWriter, *http.Request) { requests.Add(1) }, nil)
	ctx := context.Background()
	view := secondaryView(t, accountID, "cal-team")
	creation := applicationtest.Creation(view, "Synthetic planning")
	series := applicationtest.RecurringCreation(view, "Synthetic series")
	masterID := applicationtest.Must(shared.NewEventID("series-1"))
	master := applicationtest.VersionedSeriesMaster(applicationtest.SeriesMaster(view, masterID, "Synthetic series"))
	event := applicationtest.CreatedOccurrence(creation, "occ-1")
	versioned := applicationtest.Versioned(event)
	update := applicationtest.Update(versioned, "Synthetic renamed")
	invitation := applicationtest.Invitation(view, applicationtest.Must(shared.NewEventID("inv-1")), false)
	response := applicationtest.Must(domaincalendar.NewMeetingResponseRequest(
		invitation, domaincalendar.MeetingResponseDecline, true, domaincalendar.ResponseComment{}))
	baseline := requests.Load() // sign-in may precede; secondary writes must add none.

	for _, tc := range []struct {
		name string
		fn   func() error
	}{
		{"CreateEvent", func() error { _, e := p.CreateEvent(ctx, creation); return e }},
		{"RecoverEventCreation", func() error { _, e := p.RecoverEventCreation(ctx, creation); return e }},
		{"LoadVersionedEvent", func() error { _, e := p.LoadVersionedEvent(ctx, event); return e }},
		{"UpdateEvent", func() error { _, e := p.UpdateEvent(ctx, update); return e }},
		{"DeleteEvent", func() error { return p.DeleteEvent(ctx, versioned) }},
		{"CreateRecurringEvent", func() error { _, e := p.CreateRecurringEvent(ctx, series); return e }},
		{"RecoverRecurringEventCreation", func() error { _, e := p.RecoverRecurringEventCreation(ctx, series); return e }},
		{"LoadVersionedSeriesMaster", func() error { _, e := p.LoadVersionedSeriesMaster(ctx, view, masterID); return e }},
		{"UpdateSeriesMaster", func() error {
			_, e := p.UpdateSeriesMaster(ctx, applicationtest.SeriesMasterUpdate(master, "Synthetic renamed"))
			return e
		}},
		{"DeleteSeriesMaster", func() error { return p.DeleteSeriesMaster(ctx, master) }},
		{"LoadVersionedInvitation", func() error {
			_, e := p.LoadVersionedInvitation(ctx, view, masterID, false)
			return e
		}},
		{"RespondToInvitation", func() error { return p.RespondToInvitation(ctx, response) }},
	} {
		if err := tc.fn(); !errors.Is(err, appshared.ErrUnsupportedOperation) {
			t.Errorf("%s err = %v, want ErrUnsupportedOperation", tc.name, err)
		}
	}
	if got := requests.Load() - baseline; got != 0 {
		t.Fatalf("secondary writes sent %d requests, want 0", got)
	}
}

func TestProvider_SecondaryCursorsStayOnTheirCalendar(t *testing.T) {
	t.Parallel()
	var requests atomic.Int32
	var host atomic.Value
	var nextPath atomic.Value
	nextPath.Store("/v1.0/me/calendars/cal-team/calendarView/delta")
	p, accountID := connectWithMux(t, func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		host.Store(r.Host)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"value":[],"@odata.deltaLink":"https://` + r.Host + nextPath.Load().(string) + `?$deltatoken=t1"}`))
	}, nil)
	ctx := context.Background()
	view := secondaryView(t, accountID, "cal-team")
	if _, err := p.CalendarDeltaPage(ctx, view, shared.None[domaincalendar.DeltaLink]()); err != nil {
		t.Fatalf("CalendarDeltaPage(initial): %v", err)
	}
	before := requests.Load()
	primaryCursor := domaincalendar.NewDeltaLink("https://" + host.Load().(string) + "/v1.0/me/calendarView/delta?$deltatoken=t1")
	if _, err := p.CalendarDeltaPage(ctx, view, shared.Some(primaryCursor)); err == nil {
		t.Fatal("a primary calendar cursor was followed for a secondary view")
	}
	if requests.Load() != before {
		t.Fatalf("requests = %d, want %d; a cursor of another calendar must not reach the server", requests.Load(), before)
	}

	// A response that continues on another calendar is refused too.
	nextPath.Store("/v1.0/me/calendarView/delta")
	if _, err := p.CalendarDeltaPage(ctx, view, shared.None[domaincalendar.DeltaLink]()); err == nil {
		t.Fatal("a delta link of another calendar was accepted from the response")
	}
}
