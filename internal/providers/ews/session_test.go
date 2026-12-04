package ews

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"einfach-mail/internal/providers/ews/auth"
	"einfach-mail/internal/providers/ews/transport"
	"einfach-mail/internal/providers/ews/wire"
)

// reply is one scripted HTTP response.
type reply struct {
	status int
	header http.Header
	body   string
}

// recorded is what the server saw for one request.
type recorded struct {
	version, action string
	at              time.Time
}

// scriptedServer answers requests from a queue; when the queue is empty it
// keeps answering with the last reply.
type scriptedServer struct {
	mu       sync.Mutex
	replies  []reply
	requests []recorded
	respond  func(version string) (reply, bool)
}

var requestVersion = regexp.MustCompile(`RequestServerVersion[^>]*Version="([^"]+)"`)

func (s *scriptedServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if user, _, ok := r.BasicAuth(); !ok || user != "synthetic" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	body, _ := io.ReadAll(r.Body)
	version := ""
	if m := requestVersion.FindSubmatch(body); m != nil {
		version = string(m[1])
	}
	s.mu.Lock()
	s.requests = append(s.requests, recorded{version: version, action: r.Header.Get("SOAPAction"), at: time.Now()})
	rep, ok := reply{}, false
	if s.respond != nil {
		rep, ok = s.respond(version)
	}
	if !ok {
		rep = s.replies[0]
		if len(s.replies) > 1 {
			s.replies = s.replies[1:]
		}
	}
	s.mu.Unlock()
	for k, v := range rep.header {
		w.Header()[k] = v
	}
	w.Header().Set("Content-Type", "text/xml; charset=utf-8")
	w.WriteHeader(rep.status)
	_, _ = io.WriteString(w, rep.body)
}

func (s *scriptedServer) seen() []recorded {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]recorded(nil), s.requests...)
}

func newSession(t *testing.T, srv *scriptedServer) *Session {
	t.Helper()
	return NewSession(newClient(t, srv))
}

func newClient(t *testing.T, handler http.Handler) *transport.Client {
	t.Helper()
	ts := httptest.NewTLSServer(handler)
	t.Cleanup(ts.Close)
	endpoint, _ := url.Parse(ts.URL + "/EWS/Exchange.asmx")
	pool := x509.NewCertPool()
	pool.AddCert(ts.Certificate())
	basic, err := auth.NewBasic("synthetic", []byte("synthetic-password"))
	if err != nil {
		t.Fatal(err)
	}
	client, err := transport.New(transport.Config{
		Endpoint:      endpoint,
		Authenticator: basic,
		TLSConfig:     &tls.Config{RootCAs: pool},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	return client
}

const (
	online   = `<h:ServerVersionInfo xmlns:h="http://schemas.microsoft.com/exchange/services/2006/types" MajorVersion="15" MinorVersion="20" MajorBuildNumber="1" MinorBuildNumber="1" Version="V2017_07_11"/>`
	exchange = `<h:ServerVersionInfo xmlns:h="http://schemas.microsoft.com/exchange/services/2006/types" MajorVersion="14" MinorVersion="3" MajorBuildNumber="123" MinorBuildNumber="4" Version="Exchange2010_SP2"/>`
)

func envelope(header, body string) string {
	return `<?xml version="1.0" encoding="utf-8"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Header>` + header +
		`</s:Header><s:Body xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages" xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types">` +
		body + `</s:Body></s:Envelope>`
}

func folderOK(header, name string) reply {
	return reply{status: http.StatusOK, body: envelope(header, `<m:GetFolderResponse><m:ResponseMessages><m:GetFolderResponseMessage ResponseClass="Success">`+
		`<m:ResponseCode>NoError</m:ResponseCode><m:Folders><t:Folder><t:FolderId Id="root"/><t:DisplayName>`+name+`</t:DisplayName></t:Folder></m:Folders>`+
		`</m:GetFolderResponseMessage></m:ResponseMessages></m:GetFolderResponse>`)}
}

func busyMessage(backOffMS int) reply {
	return reply{status: http.StatusOK, body: envelope(online, fmt.Sprintf(`<m:GetFolderResponse><m:ResponseMessages><m:GetFolderResponseMessage ResponseClass="Error">`+
		`<m:MessageText>busy</m:MessageText><m:ResponseCode>ErrorServerBusy</m:ResponseCode><m:DescriptiveLinkKey>0</m:DescriptiveLinkKey>`+
		`<m:MessageXml><t:Value Name="BackOffMilliseconds">%d</t:Value></m:MessageXml></m:GetFolderResponseMessage></m:ResponseMessages></m:GetFolderResponse>`, backOffMS))}
}

func fault(code string) reply {
	return reply{status: http.StatusInternalServerError, body: envelope("", `<s:Fault><faultcode xmlns:a="http://schemas.microsoft.com/exchange/services/2006/types">a:`+code+
		`</faultcode><faultstring xml:lang="en-US">fault</faultstring><detail><e:ResponseCode xmlns:e="http://schemas.microsoft.com/exchange/services/2006/errors">`+code+
		`</e:ResponseCode><t:MessageXml xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types"><t:Value Name="BackOffMilliseconds">10</t:Value></t:MessageXml></detail></s:Fault>`)}
}

var getRoot = wire.GetFolder{IDs: wire.FolderIDs{wire.Distinguished("msgfolderroot")}}

func rootName(t *testing.T, resp wire.FolderResponse) string {
	t.Helper()
	msg, err := resp.Messages.Single()
	if err != nil || msg.Err() != nil {
		t.Fatalf("message: %v, %v", err, msg.Err())
	}
	folder, err := msg.Folders.Single()
	if err != nil {
		t.Fatal(err)
	}
	return folder.DisplayName
}

func TestSession_UpgradesFromServerVersionInfo(t *testing.T) {
	t.Parallel()
	srv := &scriptedServer{replies: []reply{folderOK(online, "Root")}}
	s := newSession(t, srv)
	for range 2 {
		resp, err := Call[wire.FolderResponse](t.Context(), s, getRoot)
		if err != nil || rootName(t, resp) != "Root" {
			t.Fatalf("Call: %v", err)
		}
	}
	seen := srv.seen()
	if seen[0].version != "Exchange2007_SP1" || seen[1].version != "Exchange2013_SP1" {
		t.Fatalf("versions = %q, %q", seen[0].version, seen[1].version)
	}
	if seen[0].action != wire.NSMessages+"/GetFolder" {
		t.Fatalf("SOAPAction = %q", seen[0].action)
	}
	if s.Version() != wire.Exchange2013SP1 {
		t.Fatalf("Version = %s", s.Version())
	}
}

func TestSession_LearnsVersionBeforeGatedOperation(t *testing.T) {
	t.Parallel()
	junk := reply{status: http.StatusOK, body: envelope(online, `<m:MarkAsJunkResponse><m:ResponseMessages><m:MarkAsJunkResponseMessage ResponseClass="Success">`+
		`<m:ResponseCode>NoError</m:ResponseCode><m:MovedItemId Id="moved"/></m:MarkAsJunkResponseMessage></m:ResponseMessages></m:MarkAsJunkResponse>`)}
	srv := &scriptedServer{replies: []reply{folderOK(online, "Root"), junk}}
	s := newSession(t, srv)
	resp, err := Call[wire.MarkAsJunkResponse](t.Context(), s, wire.MarkAsJunk{IsJunk: true, Move: true, IDs: wire.ItemIDs{wire.ItemID{ID: "i"}}})
	if err != nil {
		t.Fatal(err)
	}
	if msg, _ := resp.Messages.Single(); msg.MovedItemID == nil || msg.MovedItemID.ID != "moved" {
		t.Fatalf("response = %+v", resp)
	}
	seen := srv.seen()
	if len(seen) != 2 || !strings.HasSuffix(seen[0].action, "/GetFolder") || seen[1].version != "Exchange2013_SP1" {
		t.Fatalf("requests = %+v", seen)
	}

	legacy := newSession(t, &scriptedServer{replies: []reply{folderOK(exchange, "Root")}})
	_, err = Call[wire.MarkAsJunkResponse](t.Context(), legacy, wire.MarkAsJunk{IDs: wire.ItemIDs{wire.ItemID{ID: "i"}}})
	var verr *wire.VersionError
	if !errors.As(err, &verr) || verr.Negotiated != wire.Exchange2010SP2 {
		t.Fatalf("legacy err = %v", err)
	}
}

func TestSession_StepsDownOnInvalidServerVersion(t *testing.T) {
	t.Parallel()
	srv := &scriptedServer{respond: func(version string) (reply, bool) {
		if version == "Exchange2013_SP1" {
			return fault(wire.CodeInvalidServerVersion), true
		}
		return folderOK(online, "Root"), true
	}}
	s := newSession(t, srv)
	if _, err := Call[wire.FolderResponse](t.Context(), s, getRoot); err != nil {
		t.Fatal(err)
	}
	if _, err := Call[wire.FolderResponse](t.Context(), s, getRoot); err != nil {
		t.Fatalf("step-down retry: %v", err)
	}
	if _, err := Call[wire.FolderResponse](t.Context(), s, getRoot); err != nil {
		t.Fatal(err)
	}
	got := []string{}
	for _, r := range srv.seen() {
		got = append(got, r.version)
	}
	want := "Exchange2007_SP1 Exchange2013_SP1 Exchange2013 Exchange2013"
	if strings.Join(got, " ") != want || s.Version() != wire.Exchange2013 {
		t.Fatalf("versions = %v (session %s), want %s", got, s.Version(), want)
	}

	stuck := newSession(t, &scriptedServer{replies: []reply{fault(wire.CodeInvalidServerVersion)}})
	if _, err := Call[wire.FolderResponse](t.Context(), stuck, getRoot); !wire.HasCode(err, wire.CodeInvalidServerVersion) {
		t.Fatalf("baseline rejection err = %v", err)
	}
}

func TestSession_RetriesThrottledReads(t *testing.T) {
	t.Parallel()
	srv := &scriptedServer{replies: []reply{
		busyMessage(40),
		{status: http.StatusServiceUnavailable},
		folderOK(online, "Recovered"),
	}}
	s := newSession(t, srv)
	s.backoff = 10 * time.Millisecond
	resp, err := Call[wire.FolderResponse](t.Context(), s, getRoot)
	if err != nil || rootName(t, resp) != "Recovered" {
		t.Fatalf("Call: %v", err)
	}
	seen := srv.seen()
	if len(seen) != 3 {
		t.Fatalf("attempts = %d", len(seen))
	}
	if gap := seen[1].at.Sub(seen[0].at); gap < 40*time.Millisecond {
		t.Fatalf("advised BackOffMilliseconds not honoured: %v", gap)
	}
	if gap := seen[2].at.Sub(seen[1].at); gap < 5*time.Millisecond {
		t.Fatalf("unadvised backoff not applied: %v", gap)
	}
}

func TestSession_ReadThrottleExhaustion(t *testing.T) {
	t.Parallel()
	srv := &scriptedServer{replies: []reply{fault(wire.CodeServerBusy)}}
	s := newSession(t, srv)
	_, err := Call[wire.FolderResponse](t.Context(), s, getRoot)
	var throttled *transport.ThrottledError
	if !errors.As(err, &throttled) || throttled.Code != wire.CodeServerBusy || throttled.RetryAfter != 10*time.Millisecond {
		t.Fatalf("err = %v", err)
	}
	if n := len(srv.seen()); n != maxReadAttempts {
		t.Fatalf("attempts = %d, want %d", n, maxReadAttempts)
	}
}

func TestSession_WritesAreNeverRetried(t *testing.T) {
	t.Parallel()
	srv := &scriptedServer{replies: []reply{{status: http.StatusOK, body: envelope(online,
		`<m:DeleteItemResponse><m:ResponseMessages>`+
			`<m:DeleteItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode></m:DeleteItemResponseMessage>`+
			`<m:DeleteItemResponseMessage ResponseClass="Error"><m:MessageText>busy</m:MessageText><m:ResponseCode>ErrorServerBusy</m:ResponseCode>`+
			`<m:MessageXml><t:Value Name="BackOffMilliseconds">50</t:Value></m:MessageXml></m:DeleteItemResponseMessage>`+
			`</m:ResponseMessages></m:DeleteItemResponse>`)}}}
	s := newSession(t, srv)
	op := wire.DeleteItem{Type: wire.DeleteMoveToDeletedItems, IDs: wire.ItemIDs{wire.ItemID{ID: "a"}, wire.ItemID{ID: "b"}}}
	resp, err := Call[wire.SimpleResponse](t.Context(), s, op)
	if !errors.Is(err, transport.ErrThrottled) || len(resp.Messages.Items) != 2 || resp.Messages.Items[0].Err() != nil {
		t.Fatalf("partial write = %+v, %v", resp, err)
	}
	if n := len(srv.seen()); n != 1 {
		t.Fatalf("write sent %d times", n)
	}
}

func TestSession_SharedBackoffAcrossSessions(t *testing.T) {
	t.Parallel()
	srv := &scriptedServer{respond: func(string) (reply, bool) { return folderOK(online, "Root"), true }}
	client := newClient(t, srv)
	writer, reader := NewSession(client), NewSession(client)

	srv.mu.Lock()
	srv.respond = nil
	srv.replies = []reply{fault(wire.CodeServerBusy), folderOK(online, "Root")}
	srv.mu.Unlock()
	_, err := Call[wire.SimpleResponse](t.Context(), writer, wire.DeleteFolder{Type: wire.DeleteSoft, Folders: wire.FolderIDs{wire.FolderID{ID: "f"}}})
	if !errors.Is(err, transport.ErrThrottled) || errors.Is(err, transport.ErrOutcomeUnknown) {
		t.Fatalf("throttled write err = %v", err)
	}
	throttledAt := srv.seen()[0].at
	if _, err := Call[wire.FolderResponse](t.Context(), reader, getRoot); err != nil {
		t.Fatal(err)
	}
	if gap := srv.seen()[1].at.Sub(throttledAt); gap < 10*time.Millisecond {
		t.Fatalf("second session ignored the shared backoff: %v", gap)
	}
}

func TestSession_WriteOutcomeClassification(t *testing.T) {
	t.Parallel()
	write := wire.DeleteFolder{Type: wire.DeleteSoft, Folders: wire.FolderIDs{wire.FolderID{ID: "f"}}}
	tests := []struct {
		name    string
		reply   reply
		unknown bool
	}{
		{name: "html 500", reply: reply{status: http.StatusInternalServerError, body: "<html>oops</html>"}, unknown: true},
		{name: "gateway timeout", reply: reply{status: http.StatusGatewayTimeout}, unknown: true},
		{name: "unknown fault", reply: fault("ErrorInternalServerError"), unknown: true},
		{name: "schema fault", reply: fault(wire.CodeSchemaValidation), unknown: false},
		{name: "not found", reply: reply{status: http.StatusNotFound}, unknown: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s := newSession(t, &scriptedServer{replies: []reply{tt.reply}})
			_, err := Call[wire.SimpleResponse](t.Context(), s, write)
			if err == nil || errors.Is(err, transport.ErrOutcomeUnknown) != tt.unknown {
				t.Fatalf("err = %v, unknown want %v", err, tt.unknown)
			}
			_, err = Call[wire.FolderResponse](t.Context(), s, getRoot)
			if errors.Is(err, transport.ErrOutcomeUnknown) {
				t.Fatalf("read err must never be outcome-unknown: %v", err)
			}
		})
	}
	s := newSession(t, &scriptedServer{replies: []reply{{status: http.StatusNotFound}}})
	var status *StatusError
	if _, err := Call[wire.FolderResponse](t.Context(), s, getRoot); !errors.As(err, &status) || status.StatusCode != http.StatusNotFound {
		t.Fatalf("status err = %v", err)
	}
}

func TestSession_SanitizesIllegalCharacterReferences(t *testing.T) {
	t.Parallel()
	s := newSession(t, &scriptedServer{replies: []reply{folderOK(online, "In&#x0;box&#0;")}})
	resp, err := Call[wire.FolderResponse](t.Context(), s, getRoot)
	if err != nil || rootName(t, resp) != "Inbox" {
		t.Fatalf("Call: %v", err)
	}
}

func TestSession_EnsureVersionAndCallWithSize(t *testing.T) {
	t.Parallel()
	srv := &scriptedServer{replies: []reply{folderOK(exchange, "Root")}}
	s := newSession(t, srv)
	v, err := s.EnsureVersion(t.Context())
	if err != nil || v != wire.Exchange2010SP2 {
		t.Fatalf("EnsureVersion = %v, %v", v, err)
	}
	v2, err := s.EnsureVersion(t.Context())
	if err != nil || v2 != wire.Exchange2010SP2 {
		t.Fatalf("EnsureVersion cached = %v, %v", v2, err)
	}
	if len(srv.seen()) != 1 {
		t.Fatalf("expected 1 probe request, got %d", len(srv.seen()))
	}
	_, n, err := CallWithSize[wire.FolderResponse](t.Context(), s, getRoot)
	if err != nil || n == 0 {
		t.Fatalf("CallWithSize = %d, %v", n, err)
	}
}
