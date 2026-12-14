package provider_test

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
	"testing"

	appcalendar "einfach-mail/internal/application/calendar"
	appshared "einfach-mail/internal/application/shared"
	domaincalendar "einfach-mail/internal/domain/calendar"
	"einfach-mail/internal/domain/shared"
)

func mustEventID(t *testing.T, value string) shared.EventID {
	t.Helper()
	id, err := shared.NewEventID(value)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

const invitationBody = `{"id":"evt-1","type":"singleInstance","subject":"Synthetic review",` +
	`"start":{"dateTime":"2030-01-08T09:00:00.0000000","timeZone":"UTC"},` +
	`"end":{"dateTime":"2030-01-08T10:00:00.0000000","timeZone":"UTC"},"isAllDay":false,` +
	`"isOnlineMeeting":false,"isReminderOn":false,"changeKey":"ck-1","isOrganizer":false,` +
	`"organizer":{"emailAddress":{"name":"Synthetic Organizer","address":"organizer@example.test"}},` +
	`"responseStatus":{"response":"notResponded"},"attendees":[]}`

func TestProvider_MeetingInvitationLoadAndRespondMapFailuresWithoutRetry(t *testing.T) {
	t.Parallel()
	var posts atomic.Int32
	var status atomic.Int32
	status.Store(http.StatusAccepted)
	p, accountID := connectWithMux(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1.0/me/events/evt-1":
			_, _ = w.Write([]byte(invitationBody))
		case r.Method == http.MethodPost && r.URL.Path == "/v1.0/me/events/evt-1/decline":
			posts.Add(1)
			if status.Load() == http.StatusTooManyRequests {
				w.Header().Set("Retry-After", "0")
			}
			w.WriteHeader(int(status.Load()))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}, nil)
	view, _ := makeCalendarFixture(t, accountID)
	ctx := context.Background()
	event := mustEventID(t, "evt-1")

	invitation, err := p.LoadVersionedInvitation(ctx, view, event, false)
	if err != nil || invitation.Version().Value() != "ck-1" {
		t.Fatalf("LoadVersionedInvitation = (%v, %v)", invitation, err)
	}
	if _, err := p.LoadVersionedInvitation(ctx, view, mustEventID(t, "missing"), false); !errors.Is(err, appcalendar.ErrEventChanged) {
		t.Fatalf("LoadVersionedInvitation(missing) err = %v, want ErrEventChanged", err)
	}
	request, err := domaincalendar.NewMeetingResponseRequest(
		invitation, domaincalendar.MeetingResponseDecline, true, domaincalendar.ResponseComment{})
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name   string
		status int
		want   error
	}{
		{"accepted", http.StatusAccepted, nil},
		{"rate limited", http.StatusTooManyRequests, appshared.ErrRateLimited},
		{"server error", http.StatusInternalServerError, appcalendar.ErrResponseOutcomeUnknown},
		{"plain success", http.StatusOK, appcalendar.ErrResponseOutcomeUnknown},
		{"rejected", http.StatusBadRequest, appcalendar.ErrEventResponseRejected},
		{"event gone", http.StatusNotFound, appcalendar.ErrEventChanged},
		{"denied", http.StatusForbidden, appshared.ErrAccessDenied},
	} {
		status.Store(int32(tc.status))
		before := posts.Load()
		err := p.RespondToInvitation(ctx, request)
		if after := posts.Load(); after-before != 1 {
			t.Fatalf("%s: %d response attempts, want exactly 1", tc.name, after-before)
		}
		if tc.want == nil && err != nil || tc.want != nil && !errors.Is(err, tc.want) {
			t.Fatalf("%s: err = %v, want %v", tc.name, err, tc.want)
		}
	}
}

func TestProvider_RespondToAnOrganizedEventIsNotRespondable(t *testing.T) {
	t.Parallel()
	var posts atomic.Int32
	organized := `{"id":"evt-1","type":"singleInstance","subject":"Synthetic review",` +
		`"start":{"dateTime":"2030-01-08T09:00:00.0000000","timeZone":"UTC"},` +
		`"end":{"dateTime":"2030-01-08T10:00:00.0000000","timeZone":"UTC"},"isAllDay":false,` +
		`"isOnlineMeeting":false,"changeKey":"ck-1","isOrganizer":true,"attendees":[]}`
	p, accountID := connectWithMux(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			posts.Add(1)
		}
		_, _ = w.Write([]byte(organized))
	}, nil)
	view, _ := makeCalendarFixture(t, accountID)
	if _, err := p.LoadVersionedInvitation(context.Background(), view, mustEventID(t, "evt-1"), false); !errors.Is(err, appcalendar.ErrEventNotRespondable) {
		t.Fatalf("LoadVersionedInvitation err = %v, want ErrEventNotRespondable", err)
	}
	if posts.Load() != 0 {
		t.Fatal("a request other than a read was sent")
	}
}
