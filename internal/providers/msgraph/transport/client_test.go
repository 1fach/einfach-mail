package transport_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"einfach-mail/internal/providers/msgraph/auth"
	"einfach-mail/internal/providers/msgraph/transport"
)

func syntheticAccessToken(t *testing.T) *auth.AccessToken {
	t.Helper()
	tok, err := auth.NewAccessToken("synthetic-access-token", time.Date(2030, 1, 7, 10, 0, 0, 0, time.UTC), time.Hour)
	if err != nil {
		t.Fatalf("NewAccessToken: %v", err)
	}
	return tok
}

func newTLSFixture(t *testing.T, handler http.Handler) (*httptest.Server, transport.Authority, *transport.Client) {
	t.Helper()
	srv := httptest.NewTLSServer(handler)
	t.Cleanup(srv.Close)

	ep, err := url.Parse(srv.URL + "/v1.0/me")
	if err != nil {
		t.Fatalf("url.Parse: %v", err)
	}
	authority, err := transport.NewLoopbackAuthorityFromProfileEndpoint(ep)
	if err != nil {
		t.Fatalf("NewLoopbackAuthorityFromProfileEndpoint: %v", err)
	}
	client := transport.NewClient(transport.ClientConfig{
		HTTPTransport: srv.Client().Transport,
		Sleep:         func(context.Context, time.Duration) error { return nil },
	})
	return srv, authority, client
}

func TestClient_DisablesRedirectsOnAuthenticatedRequests(t *testing.T) {
	t.Parallel()

	var targetHits atomic.Int32
	target := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		targetHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()

	srv, authority, client := newTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/v1.0/me", http.StatusFound)
	}))

	meEP, _ := url.Parse(srv.URL + "/v1.0/me")
	profileURL, err := authority.ProfileURL(meEP)
	if err != nil {
		t.Fatalf("ProfileURL: %v", err)
	}
	_, err = client.Get(context.Background(), transport.ReadProfile, profileURL, syntheticAccessToken(t))
	if !errors.Is(err, transport.ErrTransport) {
		t.Fatalf("redirected GET err = %v, want ErrTransport", err)
	}
	if targetHits.Load() != 0 {
		t.Fatalf("redirect target received %d hits, want 0", targetHits.Load())
	}
}

func TestClient_SafeReadsRetryBounded429AndWritesNeverRetry(t *testing.T) {
	t.Parallel()

	t.Run("safe read retries 429 up to MaxThrottleRetries and succeeds", func(t *testing.T) {
		t.Parallel()

		var hits atomic.Int32
		var slept []time.Duration
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			n := hits.Add(1)
			if n <= 2 {
				w.Header().Set("Retry-After", "3")
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"id":"ok"}`))
		}))
		defer srv.Close()

		ep, _ := url.Parse(srv.URL + "/v1.0/me")
		authority, _ := transport.NewLoopbackAuthorityFromProfileEndpoint(ep)
		client := transport.NewClient(transport.ClientConfig{
			HTTPTransport: srv.Client().Transport,
			Sleep: func(_ context.Context, d time.Duration) error {
				slept = append(slept, d)
				return nil
			},
		})
		target, _ := authority.ProfileURL(ep)

		body, err := client.Get(context.Background(), transport.ReadProfile, target, syntheticAccessToken(t))
		if err != nil {
			t.Fatalf("safe read after 2 retries failed: %v", err)
		}
		if string(body) != `{"id":"ok"}` || hits.Load() != 3 || len(slept) != 2 || slept[0] != 3*time.Second {
			t.Fatalf("unexpected retry sequence: hits=%d slept=%v body=%q", hits.Load(), slept, body)
		}
	})

	t.Run("writes NEVER retry on 429", func(t *testing.T) {
		t.Parallel()

		var hits atomic.Int32
		_, authority, client := newTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			hits.Add(1)
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
		}))

		tok := syntheticAccessToken(t)
		sendURL, _ := authority.MailSendURL()
		moveURL, _ := authority.MessageMoveURL("msg-1")
		copyURL, _ := authority.MessageCopyURL("msg-1")
		patchURL, _ := authority.MessageUpdateURL("msg-1")
		folderMoveURL, _ := authority.FolderMoveURL("folder-1")
		folderRenameURL, _ := authority.FolderRenameURL("folder-1")
		eventCreateURL, _ := authority.PrimaryCalendarEventsURL()
		eventURL, _ := authority.CalendarEventURL("evt-1")
		draftSendURL, _ := authority.MessageSendDraftURL("draft-1")

		calls := []struct {
			name    string
			call    func() error
			wantErr error
		}{
			{"PostMail", func() error { return client.PostMail(context.Background(), sendURL, tok, []byte(`{}`)) }, transport.ErrRateLimited},
			{"SendDraft", func() error { return client.SendDraft(context.Background(), draftSendURL, tok) }, transport.ErrRateLimited},
			{"PostMessageMove", func() error {
				_, err := client.PostJSON(context.Background(), transport.PostJSONRequest{Operation: transport.PostMessageMove, URL: moveURL, Body: []byte(`{}`)}, tok)
				return err
			}, transport.ErrRateLimited},
			{"PostMessageCopy", func() error {
				_, err := client.PostJSON(context.Background(), transport.PostJSONRequest{Operation: transport.PostMessageCopy, URL: copyURL, Body: []byte(`{}`)}, tok)
				return err
			}, transport.ErrMessageCopyOutcomeUnknown},
			{"PatchMessageUpdate", func() error {
				_, err := client.PatchJSON(context.Background(), transport.PatchJSONRequest{Operation: transport.PatchMessageUpdate, URL: patchURL, Body: []byte(`{}`)}, tok)
				return err
			}, transport.ErrRateLimited},
			{"PostFolderMove", func() error {
				_, err := client.PostJSON(context.Background(), transport.PostJSONRequest{Operation: transport.PostFolderMove, URL: folderMoveURL, Body: []byte(`{}`)}, tok)
				return err
			}, transport.ErrFolderWriteOutcomeUnknown},
			{"PatchFolderRename", func() error {
				_, err := client.PatchJSON(context.Background(), transport.PatchJSONRequest{Operation: transport.PatchFolderRename, URL: folderRenameURL, Body: []byte(`{}`)}, tok)
				return err
			}, transport.ErrFolderWriteOutcomeUnknown},
			{"PostCalendarEventCreate", func() error {
				_, err := client.PostJSON(context.Background(), transport.PostJSONRequest{Operation: transport.PostCalendarEventCreate, URL: eventCreateURL, Body: []byte(`{}`)}, tok)
				return err
			}, transport.ErrCalendarEventCreationOutcomeUnknown},
			{"PatchCalendarEventUpdate", func() error {
				_, err := client.PatchJSON(context.Background(), transport.PatchJSONRequest{Operation: transport.PatchCalendarEventUpdate, URL: eventURL, Body: []byte(`{}`)}, tok)
				return err
			}, transport.ErrRateLimited},
			{"DeleteCalendarEvent", func() error { return client.DeleteCalendarEvent(context.Background(), eventURL, tok, `W/"etag-1"`) }, transport.ErrRateLimited},
		}

		for _, tc := range calls {
			before := hits.Load()
			err := tc.call()
			after := hits.Load()
			if after-before != 1 {
				t.Fatalf("%s made %d HTTP attempts on 429, want strictly 1 (zero retry)", tc.name, after-before)
			}
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("%s err = %v, want %v", tc.name, err, tc.wantErr)
			}
		}
	})
}

func TestClient_DeltaHeadersAnd410AndSyncStateNotFound(t *testing.T) {
	t.Parallel()

	t.Run("message delta sends Content-Type application/json and ImmutableId and handles 410", func(t *testing.T) {
		t.Parallel()

		var seenCT, seenPrefer string
		_, authority, client := newTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			seenCT = r.Header.Get("Content-Type")
			seenPrefer = r.Header.Get("Prefer")
			w.Header().Set("Location", "https://"+r.Host+"/v1.0/me/mailFolders/f1/messages/delta?$deltatoken=&$select="+transport.MessageSelect)
			w.WriteHeader(http.StatusGone)
		}))

		target, _ := authority.FolderMessageDeltaURL("f1")
		resp, err := client.GetMessageDelta(context.Background(), target, syntheticAccessToken(t))
		if err != nil {
			t.Fatalf("GetMessageDelta: %v", err)
		}
		if seenCT != "application/json" || seenPrefer != `IdType="ImmutableId"` {
			t.Fatalf("unexpected delta headers: Content-Type=%q Prefer=%q", seenCT, seenPrefer)
		}
		loc, ok := resp.ResetLocation.Get()
		if !resp.IsReset || !ok || !strings.Contains(loc, "$deltatoken=") {
			t.Fatalf("expected 410 reset location, got %+v", resp)
		}
	})

	t.Run("calendar continuation classifies 410 Gone, exact syncStateNotFound, and other 4xx as a rejected cursor", func(t *testing.T) {
		t.Parallel()

		srv, authority, client := newTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Content-Type") != "application/json" || r.Header.Get("Prefer") != `IdType="ImmutableId"` {
				t.Errorf("calendar delta missing required headers: CT=%q Prefer=%q", r.Header.Get("Content-Type"), r.Header.Get("Prefer"))
			}
			switch r.URL.RawQuery {
			case "case=410":
				w.Header().Set("Location", "https://"+r.Host+"/v1.0/me/calendarView/delta?startDateTime=2030-01-07T00%3A00%3A00Z&endDateTime=2030-01-14T00%3A00%3A00Z&$deltatoken=")
				w.WriteHeader(http.StatusGone)
			case "case=syncStateNotFound":
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":{"code":"syncStateNotFound","message":"expired"}}`))
			case "case=unrelated400":
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":{"code":"BadRequest","message":"Invalid delta token"}}`))
			case "case=unrelated404":
				w.WriteHeader(http.StatusNotFound)
			case "case=server500":
				w.WriteHeader(http.StatusInternalServerError)
			case "case=ambiguous":
				w.Header().Add("Location", "https://"+r.Host+"/v1.0/me/calendarView/delta")
				w.Header().Add("Location", "https://evil.example/v1.0/me/calendarView/delta")
				w.WriteHeader(http.StatusGone)
			}
		}))

		tok := syntheticAccessToken(t)
		u410, _ := authority.OpaqueLink(srv.URL + "/v1.0/me/calendarView/delta?case=410")
		if _, err := client.GetCalendarDelta(context.Background(), transport.CalendarDeltaInitial, u410, tok); !errors.Is(err, transport.ErrTransport) {
			t.Fatalf("Initial 410 err = %v, want ErrTransport", err)
		}
		res410, err := client.GetCalendarDelta(context.Background(), transport.CalendarDeltaContinuation, u410, tok)
		if err != nil || !res410.IsReset || !res410.ResetLocation.IsSome() {
			t.Fatalf("Continuation 410 = (%+v, %v), want reset with location", res410, err)
		}

		uSync, _ := authority.OpaqueLink(srv.URL + "/v1.0/me/calendarView/delta?case=syncStateNotFound")
		resSync, err := client.GetCalendarDelta(context.Background(), transport.CalendarDeltaContinuation, uSync, tok)
		if err != nil || !resSync.IsReset || resSync.ResetLocation.IsSome() {
			t.Fatalf("Continuation syncStateNotFound = (%+v, %v), want reset without location", resSync, err)
		}

		uUnrel, _ := authority.OpaqueLink(srv.URL + "/v1.0/me/calendarView/delta?case=unrelated400")
		if _, err := client.GetCalendarDelta(context.Background(), transport.CalendarDeltaContinuation, uUnrel, tok); !errors.Is(err, transport.ErrDeltaCursorRejected) {
			t.Fatalf("continuation 400 err = %v, want ErrDeltaCursorRejected", err)
		}
		if _, err := client.GetCalendarDelta(context.Background(), transport.CalendarDeltaInitial, uUnrel, tok); !errors.Is(err, transport.ErrTransport) || errors.Is(err, transport.ErrDeltaCursorRejected) {
			t.Fatalf("initial 400 err = %v, want only ErrTransport", err)
		}
		u404, _ := authority.OpaqueLink(srv.URL + "/v1.0/me/calendarView/delta?case=unrelated404")
		if _, err := client.GetCalendarDelta(context.Background(), transport.CalendarDeltaContinuation, u404, tok); !errors.Is(err, transport.ErrDeltaCursorRejected) {
			t.Fatalf("continuation 404 err = %v, want ErrDeltaCursorRejected", err)
		}
		u500, _ := authority.OpaqueLink(srv.URL + "/v1.0/me/calendarView/delta?case=server500")
		if _, err := client.GetCalendarDelta(context.Background(), transport.CalendarDeltaContinuation, u500, tok); !errors.Is(err, transport.ErrTransport) || errors.Is(err, transport.ErrDeltaCursorRejected) {
			t.Fatalf("continuation 500 err = %v, want only ErrTransport", err)
		}

		uAmb, _ := authority.OpaqueLink(srv.URL + "/v1.0/me/calendarView/delta?case=ambiguous")
		if _, err := client.GetCalendarDelta(context.Background(), transport.CalendarDeltaContinuation, uAmb, tok); !errors.Is(err, transport.ErrUnsafeLink) {
			t.Fatalf("ambiguous Location err = %v, want ErrUnsafeLink", err)
		}
	})
}

func TestClient_ResponseByteCapsAndWriteHeaders(t *testing.T) {
	t.Parallel()

	t.Run("oversized response body returns ErrResponseTooLarge", func(t *testing.T) {
		t.Parallel()

		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(strings.Repeat("x", 1025)))
		}))
		defer srv.Close()

		ep, _ := url.Parse(srv.URL + "/v1.0/me")
		authority, _ := transport.NewLoopbackAuthorityFromProfileEndpoint(ep)
		client := transport.NewClient(transport.ClientConfig{
			HTTPTransport:        srv.Client().Transport,
			MaxResponseBodyBytes: 1024,
		})
		target, _ := authority.ProfileURL(ep)

		if _, err := client.Get(context.Background(), transport.ReadProfile, target, syntheticAccessToken(t)); !errors.Is(err, transport.ErrResponseTooLarge) {
			t.Fatalf("oversized body err = %v, want ErrResponseTooLarge", err)
		}
	})

	t.Run("message copy 400 requires valid Graph error JSON", func(t *testing.T) {
		t.Parallel()

		_, authority, client := newTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Prefer") != `IdType="ImmutableId"` {
				t.Errorf("copy missing ImmutableId Prefer header")
			}
			w.WriteHeader(http.StatusBadRequest)
			if strings.HasSuffix(r.URL.Path, "valid/copy") {
				_, _ = w.Write([]byte(`{"error":{"code":"ErrorFolderNotFound","message":"missing"}}`))
				return
			}
			_, _ = w.Write([]byte(`not-json`))
		}))

		validURL, _ := authority.MessageCopyURL("valid")
		if _, err := client.PostJSON(context.Background(), transport.PostJSONRequest{
			Operation: transport.PostMessageCopy,
			URL:       validURL,
			Body:      []byte(`{"destinationId":"d"}`),
		}, syntheticAccessToken(t)); !errors.Is(err, transport.ErrTransport) {
			t.Fatalf("valid Graph 400 err = %v, want ErrTransport", err)
		}

		badURL, _ := authority.MessageCopyURL("bad")
		if _, err := client.PostJSON(context.Background(), transport.PostJSONRequest{
			Operation: transport.PostMessageCopy,
			URL:       badURL,
			Body:      []byte(`{"destinationId":"d"}`),
		}, syntheticAccessToken(t)); !errors.Is(err, transport.ErrMessageCopyOutcomeUnknown) {
			t.Fatalf("malformed 400 err = %v, want ErrMessageCopyOutcomeUnknown", err)
		}
	})

	t.Run("folder move omits Prefer header and delete calendar event checks ETag and If-Match", func(t *testing.T) {
		t.Parallel()

		var seenFolderPrefer, seenDeleteIfMatch, seenDeletePrefer string
		_, authority, client := newTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.Contains(r.URL.Path, "/mailFolders/") {
				seenFolderPrefer = r.Header.Get("Prefer")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"id":"f1","parentFolderId":"dest"}`))
				return
			}
			seenDeleteIfMatch = r.Header.Get("If-Match")
			seenDeletePrefer = r.Header.Get("Prefer")
			w.WriteHeader(http.StatusNoContent)
		}))

		tok := syntheticAccessToken(t)
		fURL, _ := authority.FolderMoveURL("f1")
		if _, err := client.PostJSON(context.Background(), transport.PostJSONRequest{
			Operation: transport.PostFolderMove,
			URL:       fURL,
			Body:      []byte(`{"destinationId":"dest"}`),
		}, tok); err != nil {
			t.Fatalf("PostFolderMove: %v", err)
		}
		if seenFolderPrefer != "" {
			t.Fatalf("PostFolderMove unexpectedly sent Prefer=%q", seenFolderPrefer)
		}

		eURL, _ := authority.CalendarEventURL("e1")
		if err := client.DeleteCalendarEvent(context.Background(), eURL, tok, "invalid-etag"); !errors.Is(err, transport.ErrInvalidResponse) {
			t.Fatalf("invalid ETag err = %v, want ErrInvalidResponse", err)
		}
		if err := client.DeleteCalendarEvent(context.Background(), eURL, tok, `W/"etag-abc"`); err != nil {
			t.Fatalf("DeleteCalendarEvent: %v", err)
		}
		if seenDeleteIfMatch != `W/"etag-abc"` || seenDeletePrefer != `IdType="ImmutableId"` {
			t.Fatalf("delete headers: If-Match=%q Prefer=%q", seenDeleteIfMatch, seenDeletePrefer)
		}
	})
}
