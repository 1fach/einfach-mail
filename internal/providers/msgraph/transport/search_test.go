package transport_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared/redacttest"
	"einfach-mail/internal/providers/msgraph/transport"
)

const searchURLPrefix = "https://graph.microsoft.com/v1.0/me/mailFolders/folder-1/messages?$search="

const searchURLSuffix = "&$select=id%2Csubject%2Cfrom%2Csender%2CreceivedDateTime%2CisRead%2Cflag%2CbodyPreview%2ChasAttachments%2Cimportance%2CinferenceClassification%2Ccategories%2CisDraft&$top=50"

func searchQuery(t *testing.T, text string) mail.SearchQuery {
	t.Helper()
	q, err := mail.ParseSearchQuery(text)
	if err != nil {
		t.Fatalf("ParseSearchQuery(%q): %v", text, err)
	}
	return q
}

// The user's text is always one KQL phrase: backslash and double quote are
// escaped with a backslash, the phrase is quoted, and the whole value is
// percent-encoded with %20 for space.
func TestAuthority_FolderSearchMessagesURLEscapesTheQueryAsOnePhrase(t *testing.T) {
	t.Parallel()
	authority := mustProdAuthority(t)
	for name, tc := range map[string]struct{ text, want string }{
		"words":           {"quarterly report", "%22quarterly%20report%22"},
		"quote":           {`say "hi"`, "%22say%20%5C%22hi%5C%22%22"},
		"quote and OR":    {`a" OR from:x`, "%22a%5C%22%20OR%20from%3Ax%22"},
		"backslash":       {`c:\temp`, "%22c%3A%5C%5Ctemp%22"},
		"backslash+quote": {`\"`, "%22%5C%5C%5C%22%22"},
		"operators":       {"a AND (b) * subject:x", "%22a%20AND%20%28b%29%20%2A%20subject%3Ax%22"},
		"percent plus":    {"50% + 1", "%2250%25%20%2B%201%22"},
		"non-ascii":       {"café 東京", "%22caf%C3%A9%20%E6%9D%B1%E4%BA%AC%22"},
		"ampersand":       {"a&$top=999", "%22a%26%24top%3D999%22"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got, err := authority.FolderSearchMessagesURL("folder-1", searchQuery(t, tc.text))
			if err != nil {
				t.Fatalf("FolderSearchMessagesURL: %v", err)
			}
			if want := searchURLPrefix + tc.want + searchURLSuffix; got.Raw() != want {
				t.Fatalf("URL = %s\nwant  %s", got.Raw(), want)
			}
		})
	}
}

func TestAuthority_FolderSearchMessagesURLSendsNoOrderFilterOrSkip(t *testing.T) {
	t.Parallel()
	got, err := mustProdAuthority(t).FolderSearchMessagesURL("folder-1", searchQuery(t, "report"))
	if err != nil {
		t.Fatalf("FolderSearchMessagesURL: %v", err)
	}
	for _, forbidden := range []string{"$orderby", "$filter", "$skip", "$count", "/beta/"} {
		if strings.Contains(got.Raw(), forbidden) {
			t.Errorf("search URL contains %s: %s", forbidden, got.Raw())
		}
	}
	if !strings.Contains(got.Raw(), "$top=50") {
		t.Errorf("search URL has no $top=50: %s", got.Raw())
	}
}

func TestAuthority_FolderSearchMessagesURLEscapesTheFolderIDAndRejectsBadInput(t *testing.T) {
	t.Parallel()
	authority := mustProdAuthority(t)
	got, err := authority.FolderSearchMessagesURL("AAMk=/x?y", searchQuery(t, "report"))
	if err != nil {
		t.Fatalf("FolderSearchMessagesURL: %v", err)
	}
	if !strings.HasPrefix(got.Raw(), "https://graph.microsoft.com/v1.0/me/mailFolders/AAMk=%2Fx%3Fy/messages?$search=") {
		t.Errorf("folder id not escaped as one path segment: %s", got.Raw())
	}
	if _, err := authority.FolderSearchMessagesURL("", searchQuery(t, "report")); !errors.Is(err, transport.ErrInvalidRecord) {
		t.Errorf("empty folder id error = %v, want ErrInvalidRecord", err)
	}
	if _, err := authority.FolderSearchMessagesURL("folder-1", mail.SearchQuery{}); !errors.Is(err, transport.ErrInvalidRecord) {
		t.Errorf("zero query error = %v, want ErrInvalidRecord", err)
	}
}

// The URL carries the query, so it prints redacted like every Graph URL.
func TestAuthority_FolderSearchMessagesURLIsRedactedWhenFormatted(t *testing.T) {
	t.Parallel()
	got, err := mustProdAuthority(t).FolderSearchMessagesURL("folder-1", searchQuery(t, "canary-search-text"))
	if err != nil {
		t.Fatalf("FolderSearchMessagesURL: %v", err)
	}
	if text := redacttest.Format(got); strings.Contains(text, "canary-search-text") {
		t.Fatalf("formatted URL leaks the query: %q", text)
	}
}

// Graph does not honor Prefer IdType="ImmutableId" on $search and answers with
// REST ids, so the search GET asks for none and the ids are translated after.
func TestClient_SearchReadSendsNeitherPreferNorConsistencyLevel(t *testing.T) {
	t.Parallel()
	var prefer, consistency, method string
	_, authority, client := newTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		prefer, consistency, method = r.Header.Get("Prefer"), r.Header.Get("ConsistencyLevel"), r.Method
		_, _ = w.Write([]byte(`{"value":[]}`))
	}))
	target, err := authority.FolderSearchMessagesURL("folder-1", searchQuery(t, "report"))
	if err != nil {
		t.Fatalf("FolderSearchMessagesURL: %v", err)
	}
	if _, err := client.Get(context.Background(), transport.ReadSearchMessages, target, syntheticAccessToken(t)); err != nil {
		t.Fatalf("Get: %v", err)
	}
	if method != http.MethodGet || prefer != "" || consistency != "" {
		t.Fatalf("method=%q Prefer=%q ConsistencyLevel=%q, want a plain GET", method, prefer, consistency)
	}
}

func TestClient_SearchReadClassifiesRejectionAndThrottling(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		status int
		want   error
	}{
		"400 rejected search": {http.StatusBadRequest, transport.ErrSearchRejected},
		"401":                 {http.StatusUnauthorized, transport.ErrAccessTokenRejected},
		"403":                 {http.StatusForbidden, transport.ErrAccessDenied},
		"500":                 {http.StatusInternalServerError, transport.ErrTransport},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, authority, client := newTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(`{"error":{"message":"canary-search-text is not valid KQL"}}`))
			}))
			target, _ := authority.FolderSearchMessagesURL("folder-1", searchQuery(t, "canary-search-text"))
			_, err := client.Get(context.Background(), transport.ReadSearchMessages, target, syntheticAccessToken(t))
			if !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
			if strings.Contains(err.Error(), "canary-search-text") {
				t.Fatalf("error leaks the server's message or the query: %q", err)
			}
		})
	}

	t.Run("429 gives up after the bounded retries", func(t *testing.T) {
		t.Parallel()
		_, authority, client := newTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
		}))
		target, _ := authority.FolderSearchMessagesURL("folder-1", searchQuery(t, "report"))
		_, err := client.Get(context.Background(), transport.ReadSearchMessages, target, syntheticAccessToken(t))
		if !errors.Is(err, transport.ErrRateLimited) {
			t.Fatalf("error = %v, want ErrRateLimited", err)
		}
	})
}

// A nextLink the server returns for a search is validated like every opaque
// link: a link to another origin or outside /v1.0/ is refused.
func TestAuthority_SearchNextLinkMustStayOnTheAuthority(t *testing.T) {
	t.Parallel()
	authority := mustProdAuthority(t)
	good := "https://graph.microsoft.com/v1.0/me/mailFolders/folder-1/messages?$search=%22a%22&$top=50&$skiptoken=abc"
	if _, err := authority.OpaqueLink(good); err != nil {
		t.Fatalf("OpaqueLink(on-authority nextLink) = %v", err)
	}
	for _, bad := range []string{
		"https://evil.example/v1.0/me/mailFolders/folder-1/messages?$skiptoken=abc",
		"http://graph.microsoft.com/v1.0/me/messages?$skiptoken=abc",
		"https://graph.microsoft.com/beta/me/messages?$skiptoken=abc",
		"https://graph.microsoft.com:8443/v1.0/me/messages?$skiptoken=abc",
		"https://user@graph.microsoft.com/v1.0/me/messages?$skiptoken=abc",
	} {
		if _, err := authority.OpaqueLink(bad); !errors.Is(err, transport.ErrUnsafeLink) {
			t.Errorf("OpaqueLink(%q) = %v, want ErrUnsafeLink", bad, err)
		}
	}
}

// A search link is capped before it is parsed, so a hostile or broken server
// cannot make the client hold or send an unbounded URL.
func TestAuthority_SearchOpaqueLinkIsCappedBeforeValidation(t *testing.T) {
	t.Parallel()
	authority := mustProdAuthority(t)
	prefix := "https://graph.microsoft.com/v1.0/me/mailFolders/folder-1/messages?$search=%22a%22&$skiptoken="
	atCap := prefix + strings.Repeat("x", transport.MaxSearchLinkBytes-len(prefix))
	if _, err := authority.SearchOpaqueLink(atCap); err != nil {
		t.Fatalf("SearchOpaqueLink(link of exactly the cap) = %v", err)
	}
	over := atCap + "x"
	if _, err := authority.SearchOpaqueLink(over); !errors.Is(err, transport.ErrResponseTooLarge) {
		t.Fatalf("SearchOpaqueLink(over the cap) = %v, want ErrResponseTooLarge", err)
	}
	if _, err := authority.SearchOpaqueLink("https://evil.example/v1.0/me/messages?$skiptoken=x"); !errors.Is(err, transport.ErrUnsafeLink) {
		t.Fatalf("SearchOpaqueLink(off authority) = %v, want ErrUnsafeLink", err)
	}
}
