package wire_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"einfach-mail/internal/domain/account"
	"einfach-mail/internal/domain/mail"
	"einfach-mail/internal/providers/msgraph/transport"
	"einfach-mail/internal/providers/msgraph/wire"
)

const contactsPath = "/v1.0/me/contacts"

func contactRows(contacts []mail.Contact) []string {
	rows := make([]string, 0, len(contacts))
	for _, contact := range contacts {
		addresses := make([]string, 0, len(contact.Addresses()))
		for _, address := range contact.Addresses() {
			addresses = append(addresses, address.Value())
		}
		rows = append(rows, contact.ID()+"|"+contact.DisplayName()+"|"+strings.Join(addresses, ","))
	}
	return rows
}

func TestGraphAdvertisesReadingContacts(t *testing.T) {
	t.Parallel()
	if !wire.GraphAccountCapabilities().Mail().Supports(account.MailActionReadContacts) {
		t.Fatal("a Graph account must support reading contacts")
	}
	if wire.GraphAccountCapabilities().Mail().IsReadOnly() {
		t.Fatal("a Graph account stays writable")
	}
}

func TestAPI_ListContacts(t *testing.T) {
	t.Parallel()

	var requests atomic.Int32
	var base string
	srv, api := newWireTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Method != http.MethodGet || r.URL.Path != contactsPath {
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
		}
		if strings.Contains(r.URL.Path, "beta") {
			t.Errorf("request used the beta endpoint: %s", r.URL)
		}
		if r.URL.Query().Get("page") == "2" {
			_, _ = w.Write([]byte(`{"value":[
				{"id":"c1","displayName":"Repeated Id","emailAddresses":[{"address":"repeat@example.test"}]},
				{"id":"c5","displayName":"Elena Example","emailAddresses":[{"address":"elena@example.test"},{"address":"elena.alt@example.test"}]}
			]}`))
			return
		}
		if got := r.URL.Query().Get("$select"); got != "id,displayName,emailAddresses" {
			t.Errorf("$select = %q", got)
		}
		if got := r.URL.Query().Get("$top"); got != "100" {
			t.Errorf("$top = %q", got)
		}
		_, _ = w.Write([]byte(`{"value":[
			{"id":"c1","displayName":"Claire  Example","emailAddresses":[{"address":" claire@example.test "},{"address":"not an address"},{"name":"No address"},{"address":null},{"address":"CLAIRE@example.test"}]},
			{"id":"c2","displayName":"No Address","emailAddresses":[{"address":"broken"}]},
			{"id":"c3","displayName":null,"emailAddresses":[{"address":"nameless@example.test"}]},
			{"id":"","displayName":"Blank Id","emailAddresses":[{"address":"blank@example.test"}]},
			{"displayName":"Missing Id","emailAddresses":[{"address":"missing@example.test"}]},
			{"id":"c4","displayName":"Null Addresses","emailAddresses":null},
			{"id":"c6","displayName":"Bad\u0007Name","emailAddresses":"not a list"},
			{"id":"c7","displayName":"Control\u0007Name","emailAddresses":[{"address":"control@example.test"}]}
		],"@odata.nextLink":"` + base + contactsPath + `?page=2"}`))
	}))
	base = srv.URL

	got, err := api.ListContacts(context.Background(), syntheticToken(t))
	if err != nil {
		t.Fatalf("ListContacts: %v", err)
	}
	want := []string{
		"c1|Claire Example|claire@example.test",
		"c3||nameless@example.test",
		"c7|Control Name|control@example.test",
		"c5|Elena Example|elena@example.test,elena.alt@example.test",
	}
	if fmt.Sprint(contactRows(got)) != fmt.Sprint(want) {
		t.Fatalf("contacts = %v, want %v", contactRows(got), want)
	}
	if requests.Load() != 2 {
		t.Fatalf("requests = %d, want 2", requests.Load())
	}
}

func TestAPI_ListContactsOfAnEmptyMailboxIsEmptyNotNil(t *testing.T) {
	t.Parallel()
	_, api := newWireTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"value":[]}`))
	}))
	got, err := api.ListContacts(context.Background(), syntheticToken(t))
	if err != nil || got == nil || len(got) != 0 {
		t.Fatalf("ListContacts = %v, %v; want an empty non-nil list", got, err)
	}
}

func TestAPI_ListContactsStopsAtTheContactBoundWithoutFollowingMoreLinks(t *testing.T) {
	t.Parallel()

	var requests atomic.Int32
	var base string
	srv, api := newWireTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		var b strings.Builder
		b.WriteString(`{"value":[`)
		for i := 0; i < mail.MaxContacts+100; i++ {
			if i > 0 {
				b.WriteString(",")
			}
			fmt.Fprintf(&b, `{"id":"id%d","displayName":"","emailAddresses":[{"address":"c%d@example.test"}]}`, i, i)
		}
		b.WriteString(`],"@odata.nextLink":"` + base + contactsPath + `?page=2"}`)
		_, _ = w.Write([]byte(b.String()))
	}))
	base = srv.URL

	got, err := api.ListContacts(context.Background(), syntheticToken(t))
	if err != nil {
		t.Fatalf("ListContacts: %v", err)
	}
	if len(got) != mail.MaxContacts || got[0].ID() != "id0" || got[len(got)-1].ID() != fmt.Sprintf("id%d", mail.MaxContacts-1) {
		t.Fatalf("kept %d contacts (first %q); want the first %d in provider order", len(got), got[0].ID(), mail.MaxContacts)
	}
	if requests.Load() != 1 {
		t.Fatalf("requests = %d, want no page requested past the bound", requests.Load())
	}
}

func TestAPI_ListContactsBoundsThePageChain(t *testing.T) {
	t.Parallel()

	var base string
	var requests atomic.Int32
	srv, api := newWireTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		n := requests.Add(1)
		_, _ = fmt.Fprintf(w, `{"value":[],"@odata.nextLink":"%s%s?page=%d"}`, base, contactsPath, n+1)
	}))
	base = srv.URL
	if _, err := api.ListContacts(context.Background(), syntheticToken(t)); !errors.Is(err, transport.ErrPaginationLimitExceeded) {
		t.Fatalf("error = %v, want ErrPaginationLimitExceeded", err)
	}
	if requests.Load() != 50 || wire.MaxContactPages != 50 {
		t.Fatalf("requests = %d, limit = %d, want the traversal to stop after 50 pages", requests.Load(), wire.MaxContactPages)
	}
}

func TestAPI_ListContactsRefusesUnsafeLinks(t *testing.T) {
	t.Parallel()

	t.Run("repeated link", func(t *testing.T) {
		t.Parallel()
		var base string
		srv, api := newWireTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"value":[],"@odata.nextLink":"` + base + contactsPath + `?page=2"}`))
		}))
		base = srv.URL
		if _, err := api.ListContacts(context.Background(), syntheticToken(t)); !errors.Is(err, transport.ErrUnsafeLink) {
			t.Fatalf("error = %v, want ErrUnsafeLink", err)
		}
	})

	t.Run("another origin", func(t *testing.T) {
		t.Parallel()
		var requests atomic.Int32
		_, api := newWireTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			requests.Add(1)
			_, _ = w.Write([]byte(`{"value":[],"@odata.nextLink":"https://other.example.test/v1.0/me/contacts?page=2"}`))
		}))
		if _, err := api.ListContacts(context.Background(), syntheticToken(t)); !errors.Is(err, transport.ErrUnsafeLink) {
			t.Fatalf("error = %v, want ErrUnsafeLink", err)
		}
		if requests.Load() != 1 {
			t.Fatalf("requests = %d, the token must never go to another origin", requests.Load())
		}
	})
}

func TestAPI_ListContactsReportsDenialAndBadEnvelopes(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		status int
		body   string
		want   error
	}{
		"forbidden":      {http.StatusForbidden, `{"error":{"code":"ErrorAccessDenied"}}`, transport.ErrAccessDenied},
		"not json":       {http.StatusOK, `<html>`, transport.ErrInvalidResponse},
		"missing values": {http.StatusOK, `{}`, transport.ErrInvalidResponse},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var requests atomic.Int32
			_, api := newWireTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			if _, err := api.ListContacts(context.Background(), syntheticToken(t)); !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
			if requests.Load() != 1 {
				t.Fatalf("requests = %d, a denied or malformed read must not be repeated", requests.Load())
			}
		})
	}
}
