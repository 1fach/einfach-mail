package wire_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"einfach-mail/internal/domain/account"
	"einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/msgraph/transport"
	"einfach-mail/internal/providers/msgraph/wire"
)

type categoriesOption = shared.Option[[]mail.CategoryName]

func mustCategory(t *testing.T, raw string) mail.CategoryName {
	t.Helper()
	name, err := mail.ParseCategoryName(raw)
	if err != nil {
		t.Fatal(err)
	}
	return name
}

func categoryValues(list categoriesOption) []string {
	names, ok := list.Get()
	if !ok {
		return nil
	}
	out := make([]string, 0, len(names))
	for _, n := range names {
		out = append(out, n.Value())
	}
	return out
}

func TestGraphAdvertisesSettingCategories(t *testing.T) {
	t.Parallel()
	if !wire.GraphAccountCapabilities().Mail().Supports(account.MailActionSetCategories) {
		t.Fatal("a Graph account must support category changes")
	}
}

func TestWireMessageChange_CategoriesDecoding(t *testing.T) {
	t.Parallel()

	folder := mail.NewFolderReference(mustAccountID(t, "acc-1"), mustFolderID(t, "inbox"))
	id := mustMessageID(t, "msg-1")
	prior := shared.Some([]mail.CategoryName{mustCategory(t, "Prior")})

	cases := []struct {
		name      string
		json      string
		wantKnown bool
		want      []string
	}{
		{"list", `"categories": ["Red", "Blue"]`, true, []string{"Red", "Blue"}},
		{"empty list is known none", `"categories": []`, true, []string{}},
		{"duplicates collapse ignoring case", `"categories": ["Red", "red", "Blue"]`, true, []string{"Red", "Blue"}},
		{"omitted keeps the cached value", `"subject": "s"`, true, []string{"Prior"}},
		{"null is unknown", `"categories": null`, false, nil},
		{"string is unknown", `"categories": "Red"`, false, nil},
		{"object is unknown", `"categories": {"a": 1}`, false, nil},
		{"non string element makes the list unknown", `"categories": ["Red", 3]`, false, nil},
		{"invalid name makes the list unknown", `"categories": ["Red", "bad\u0007name"]`, false, nil},
		{"blank name makes the list unknown", `"categories": ["Red", ""]`, false, nil},
		{"too many names make the list unknown", `"categories": [` + manyNames(mail.MaxMessageCategories+1) + `]`, false, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var wireChange wire.WireMessageChange
			if err := json.Unmarshal([]byte(`{"id": "msg-1", `+tc.json+`}`), &wireChange); err != nil {
				t.Fatalf("bad categories must not fail decoding: %v", err)
			}
			change, err := wireChange.ToDomain()
			if err != nil {
				t.Fatalf("ToDomain: %v", err)
			}
			patch, ok := change.Upsert()
			if !ok {
				t.Fatal("expected an upsert change")
			}
			message := mail.NewMessage(folder, id, mail.NewMessageMetadata(
				mail.NewMessageOrigin(shared.None[mail.Mailbox](), shared.None[mail.Mailbox]()),
				time.Unix(0, 0), mail.ReadStateRead,
			).WithCategories(prior))
			message.ApplyPatch(patch)
			got := message.Metadata().Categories()
			if _, known := got.Get(); known != tc.wantKnown {
				t.Fatalf("known = %v, want %v", known, tc.wantKnown)
			}
			if tc.wantKnown {
				if names := categoryValues(got); fmt.Sprint(names) != fmt.Sprint(tc.want) {
					t.Fatalf("categories = %v, want %v", names, tc.want)
				}
			}
		})
	}
}

func manyNames(n int) string {
	parts := make([]string, 0, n)
	for i := 0; i < n; i++ {
		parts = append(parts, fmt.Sprintf(`"Name%d"`, i))
	}
	return strings.Join(parts, ",")
}

const masterCategoriesPath = "/v1.0/me/outlook/masterCategories"

type masterRow struct {
	id, name string
	color    mail.CategoryColor
}

func masterRows(list []mail.MasterCategory) []masterRow {
	rows := make([]masterRow, 0, len(list))
	for _, c := range list {
		rows = append(rows, masterRow{c.ID(), c.DisplayName().Value(), c.Color()})
	}
	return rows
}

func TestAPI_ListMasterCategories(t *testing.T) {
	t.Parallel()

	var requests atomic.Int32
	var base string
	srv, api := newWireTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Method != http.MethodGet || r.URL.Path != masterCategoriesPath {
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
		}
		if r.URL.Query().Get("page") == "2" {
			_, _ = w.Write([]byte(`{"value":[{"id":"c3","displayName":"Green","color":"preset4"}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"value":[
			{"id":"c1","displayName":"Red","color":"preset0"},
			{"id":"c2","displayName":"Plain","color":"none"},
			{"id":"c4","displayName":"Odd","color":"preset99"},
			{"id":"","displayName":"No id","color":"preset1"},
			{"id":"c5","displayName":"bad\u0007name","color":"preset1"},
			{"id":"c6","displayName":"red","color":"preset2"}
		],"@odata.nextLink":"` + base + masterCategoriesPath + `?page=2"}`))
	}))
	base = srv.URL

	got, err := api.ListMasterCategories(context.Background(), syntheticToken(t))
	if err != nil {
		t.Fatalf("ListMasterCategories: %v", err)
	}
	want := []masterRow{
		{"c1", "Red", mail.CategoryColorPreset0},
		{"c2", "Plain", mail.CategoryColorNone},
		{"c4", "Odd", mail.CategoryColorNone},
		{"c3", "Green", mail.CategoryColorPreset4},
	}
	if fmt.Sprint(masterRows(got)) != fmt.Sprint(want) {
		t.Fatalf("catalog = %v, want %v", masterRows(got), want)
	}
	if requests.Load() != 2 {
		t.Fatalf("requests = %d, want 2", requests.Load())
	}
}

func TestAPI_ListMasterCategoriesBoundsTheCatalog(t *testing.T) {
	t.Parallel()

	t.Run("too many pages", func(t *testing.T) {
		t.Parallel()
		var base string
		var requests atomic.Int32
		srv, api := newWireTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n := requests.Add(1)
			_, _ = fmt.Fprintf(w, `{"value":[],"@odata.nextLink":"%s%s?page=%d"}`, base, masterCategoriesPath, n+1)
		}))
		base = srv.URL
		if _, err := api.ListMasterCategories(context.Background(), syntheticToken(t)); !errors.Is(err, transport.ErrPaginationLimitExceeded) {
			t.Fatalf("error = %v, want ErrPaginationLimitExceeded", err)
		}
		// The catalog holds at most 500 entries, so ten pages is already generous.
		if requests.Load() != 10 {
			t.Fatalf("requests = %d, want the traversal to stop after 10 pages", requests.Load())
		}
	})

	t.Run("too many categories", func(t *testing.T) {
		t.Parallel()
		_, api := newWireTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			var b strings.Builder
			b.WriteString(`{"value":[`)
			for i := 0; i <= mail.MaxMasterCategories; i++ {
				if i > 0 {
					b.WriteString(",")
				}
				fmt.Fprintf(&b, `{"id":"id%d","displayName":"Name%d","color":"none"}`, i, i)
			}
			b.WriteString(`]}`)
			_, _ = w.Write([]byte(b.String()))
		}))
		if _, err := api.ListMasterCategories(context.Background(), syntheticToken(t)); !errors.Is(err, transport.ErrPaginationLimitExceeded) {
			t.Fatalf("error = %v, want ErrPaginationLimitExceeded", err)
		}
	})

	t.Run("loop", func(t *testing.T) {
		t.Parallel()
		var base string
		srv, api := newWireTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"value":[],"@odata.nextLink":"` + base + masterCategoriesPath + `?$select=id,displayName,color"}`))
		}))
		base = srv.URL
		if _, err := api.ListMasterCategories(context.Background(), syntheticToken(t)); !errors.Is(err, transport.ErrUnsafeLink) {
			t.Fatalf("error = %v, want ErrUnsafeLink", err)
		}
	})

	t.Run("off authority link", func(t *testing.T) {
		t.Parallel()
		_, api := newWireTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"value":[],"@odata.nextLink":"https://example.test/v1.0/me/outlook/masterCategories?page=2"}`))
		}))
		if _, err := api.ListMasterCategories(context.Background(), syntheticToken(t)); err == nil {
			t.Fatal("a link off the Graph authority must be refused")
		}
	})

	t.Run("malformed body", func(t *testing.T) {
		t.Parallel()
		_, api := newWireTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"value":"nope"}`))
		}))
		if _, err := api.ListMasterCategories(context.Background(), syntheticToken(t)); !errors.Is(err, transport.ErrInvalidResponse) {
			t.Fatalf("error = %v, want ErrInvalidResponse", err)
		}
	})

	t.Run("forbidden", func(t *testing.T) {
		t.Parallel()
		_, api := newWireTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusForbidden)
		}))
		if _, err := api.ListMasterCategories(context.Background(), syntheticToken(t)); !errors.Is(err, transport.ErrAccessDenied) {
			t.Fatalf("error = %v, want ErrAccessDenied", err)
		}
	})
}

func TestCategoriesPatchBody(t *testing.T) {
	t.Parallel()
	body, err := wire.CategoriesPatchBody([]mail.CategoryName{mustCategory(t, "Red"), mustCategory(t, "Blue")})
	if err != nil || string(body) != `{"categories":["Red","Blue"]}` {
		t.Fatalf("body = %s, err = %v", body, err)
	}
	for name, input := range map[string][]mail.CategoryName{"empty": {}, "nil": nil} {
		body, err := wire.CategoriesPatchBody(input)
		if err != nil || string(body) != `{"categories":[]}` {
			t.Fatalf("%s body = %s, err = %v; clearing must send an empty list, never null", name, body, err)
		}
	}
	if _, err := wire.CategoriesPatchBody([]mail.CategoryName{{}}); !errors.Is(err, transport.ErrInvalidRecord) {
		t.Fatalf("zero name error = %v", err)
	}
}

func TestConfirmCategoriesResponse(t *testing.T) {
	t.Parallel()
	requested := []mail.CategoryName{mustCategory(t, "Red"), mustCategory(t, "Blue")}
	cases := []struct {
		name string
		body string
		ok   bool
	}{
		{"same", `{"categories":["Red","Blue"]}`, true},
		{"reordered", `{"categories":["Blue","Red"]}`, true},
		{"case differs", `{"categories":["red","BLUE"]}`, true},
		{"missing", `{"id":"m"}`, false},
		{"null", `{"categories":null}`, false},
		{"not an array", `{"categories":"Red"}`, false},
		{"non string element", `{"categories":["Red",2]}`, false},
		{"subset", `{"categories":["Red"]}`, false},
		{"superset", `{"categories":["Red","Blue","Green"]}`, false},
		{"empty", `{"categories":[]}`, false},
		{"invalid json", `{`, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := wire.ConfirmCategoriesResponse([]byte(tc.body), requested)
			if tc.ok {
				if err != nil || len(got) != 2 {
					t.Fatalf("got = %v, err = %v", got, err)
				}
				return
			}
			if !errors.Is(err, transport.ErrMessageUpdateOutcomeUnknown) {
				t.Fatalf("error = %v, want ErrMessageUpdateOutcomeUnknown", err)
			}
		})
	}
	if _, err := wire.ConfirmCategoriesResponse([]byte(`{"categories":[]}`), []mail.CategoryName{}); err != nil {
		t.Fatalf("an empty request must accept an empty echo: %v", err)
	}
}

func TestAPI_SetMessageCategoriesSendsOnePatch(t *testing.T) {
	t.Parallel()

	var patches atomic.Int32
	var body string
	_, api := newWireTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		patches.Add(1)
		raw, _ := io.ReadAll(r.Body)
		body = string(raw)
		if r.Method != http.MethodPatch || r.URL.Path != "/v1.0/me/messages/msg-1" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
		}
		_, _ = w.Write([]byte(`{"id":"msg-1","categories":["red"]}`))
	}))
	got, err := api.SetMessageCategories(context.Background(), mustMessageID(t, "msg-1"), []mail.CategoryName{mustCategory(t, "Red")}, syntheticToken(t))
	if err != nil || len(got) != 1 {
		t.Fatalf("SetMessageCategories = (%v, %v)", got, err)
	}
	if patches.Load() != 1 || body != `{"categories":["Red"]}` {
		t.Fatalf("PATCH count = %d, body = %s", patches.Load(), body)
	}
}

func TestAPI_SetMessageCategoriesRefusesWhatItCannotConfirm(t *testing.T) {
	t.Parallel()

	var patches atomic.Int32
	_, api := newWireTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		patches.Add(1)
		_, _ = w.Write([]byte(`{"categories":["Other"]}`))
	}))
	_, err := api.SetMessageCategories(context.Background(), mustMessageID(t, "msg-1"), []mail.CategoryName{mustCategory(t, "Red")}, syntheticToken(t))
	if !errors.Is(err, transport.ErrMessageUpdateOutcomeUnknown) {
		t.Fatalf("mismatched echo error = %v", err)
	}
	if patches.Load() != 1 {
		t.Fatalf("PATCH count = %d, a mismatch must never be retried", patches.Load())
	}
	if _, err := api.SetMessageCategories(context.Background(), mustMessageID(t, "msg-1"), []mail.CategoryName{{}}, syntheticToken(t)); !errors.Is(err, transport.ErrInvalidRecord) || patches.Load() != 1 {
		t.Fatalf("invalid name error = %v, patches = %d", err, patches.Load())
	}
}

func TestAPI_ListMasterCategoriesKeepsTheFirstEntryOfARepeatedID(t *testing.T) {
	t.Parallel()

	_, api := newWireTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"value":[
			{"id":"c1","displayName":"Red","color":"preset0"},
			{"id":"c1","displayName":"Crimson","color":"preset1"},
			{"id":"c2","displayName":"Blue","color":"preset7"}
		]}`))
	}))
	got, err := api.ListMasterCategories(context.Background(), syntheticToken(t))
	if err != nil {
		t.Fatalf("ListMasterCategories: %v", err)
	}
	want := []masterRow{
		{"c1", "Red", mail.CategoryColorPreset0},
		{"c2", "Blue", mail.CategoryColorPreset7},
	}
	if fmt.Sprint(masterRows(got)) != fmt.Sprint(want) {
		t.Fatalf("catalog = %v, want %v: a repeated id would fail the whole cache replace", masterRows(got), want)
	}
}
