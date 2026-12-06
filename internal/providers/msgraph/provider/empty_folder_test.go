package provider_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/msgraph/wire"
)

// emptyGraph serves a Deleted Items listing of ids and counts the $batch posts.
type emptyGraph struct {
	mu      sync.Mutex
	ids     []string
	listErr int
	batch   func(w http.ResponseWriter, n int)
	batches int
	gets    int
}

func (g *emptyGraph) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/v1.0/$batch":
		g.batches++
		g.batch(w, g.batches)
	case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/mailFolders/deleted-folder/messages"):
		g.gets++
		if g.listErr != 0 {
			w.WriteHeader(g.listErr)
			return
		}
		items := make([]string, 0, len(g.ids))
		for _, id := range g.ids {
			items = append(items, fmt.Sprintf(`{"id":%q}`, id))
		}
		_, _ = fmt.Fprintf(w, `{"value":[%s]}`, strings.Join(items, ","))
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func deletedItemsRef(t *testing.T, accountID shared.AccountID) domainmail.FolderReference {
	t.Helper()
	folderID, err := shared.NewFolderID("deleted-folder")
	if err != nil {
		t.Fatal(err)
	}
	return domainmail.NewFolderReference(accountID, folderID)
}

func syntheticIDs(n int) []string {
	ids := make([]string, n)
	for i := range ids {
		ids[i] = fmt.Sprintf("em-verify-%03d", i)
	}
	return ids
}

func TestProvider_EmptyFolderIsADeclaredCapability(t *testing.T) {
	t.Parallel()
	p, accountID := connectWithMux(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotFound) }, nil)
	caps, err := p.MailCapabilities(context.Background(), accountID)
	if err != nil || !caps.Supports(domainaccount.MailActionEmptyDeletedItems) {
		t.Fatalf("MailCapabilities() = %v, %v; want EmptyDeletedItems supported", caps, err)
	}
}

func TestProvider_EmptyFolderReportsWhatTheServerConfirmed(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		ids       []string
		batch     func(w http.ResponseWriter, n int)
		kind      appmail.EmptyFolderReportKind
		deleted   int
		failed    int
		uncertain int
		notTried  int
	}{
		{
			name: "nothing in the folder",
			ids:  nil,
			kind: appmail.EmptyFolderNothing,
		},
		{
			name: "everything deleted",
			ids:  syntheticIDs(20),
			batch: func(w http.ResponseWriter, _ int) {
				parts := make([]string, 0, 20)
				for i := 1; i <= 20; i++ {
					parts = append(parts, fmt.Sprintf(`{"id":"%d","status":204}`, i))
				}
				_, _ = fmt.Fprintf(w, `{"responses":[%s]}`, strings.Join(parts, ","))
			},
			kind: appmail.EmptyFolderItems, deleted: 20,
		},
		{
			name: "one sub-request refused",
			ids:  syntheticIDs(3),
			batch: func(w http.ResponseWriter, _ int) {
				_, _ = w.Write([]byte(`{"responses":[{"id":"1","status":204},{"id":"2","status":403},{"id":"3","status":204}]}`))
			},
			kind: appmail.EmptyFolderItems, deleted: 2, failed: 1,
		},
		{
			name:  "lost batch response",
			ids:   syntheticIDs(3),
			batch: func(w http.ResponseWriter, _ int) { w.WriteHeader(http.StatusBadGateway) },
			kind:  appmail.EmptyFolderItems, uncertain: 3,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := &emptyGraph{ids: test.ids, batch: test.batch}
			p, accountID := connectWithMux(t, g.ServeHTTP, nil)

			report, err := p.EmptyFolder(context.Background(), deletedItemsRef(t, accountID))
			if err != nil {
				t.Fatalf("EmptyFolder() error = %v", err)
			}
			if report.Kind() != test.kind {
				t.Fatalf("kind = %v, want %v", report.Kind(), test.kind)
			}
			if test.kind == appmail.EmptyFolderItems {
				c := report.Counts()
				if c.Deleted() != test.deleted || c.Failed() != test.failed || c.Uncertain() != test.uncertain || c.NotAttempted() != test.notTried {
					t.Fatalf("counts = %+v", c)
				}
			}
		})
	}
}

func TestProvider_EmptyFolderListingFailureIsDefiniteAndWritesNothing(t *testing.T) {
	t.Parallel()
	g := &emptyGraph{listErr: http.StatusForbidden, batch: func(http.ResponseWriter, int) {}}
	p, accountID := connectWithMux(t, g.ServeHTTP, nil)

	_, err := p.EmptyFolder(context.Background(), deletedItemsRef(t, accountID))
	if err == nil || errors.Is(err, appmail.ErrEmptyFolderOutcomeUnknown) {
		t.Fatalf("error = %v, want a definite failure", err)
	}
	if g.batches != 0 {
		t.Fatalf("%d batch(es) were sent after a failed listing", g.batches)
	}
}

func TestProvider_EmptyFolderPastTheBudgetIsARefusalNamingTheLimit(t *testing.T) {
	t.Parallel()
	g := &emptyGraph{
		ids:   syntheticIDs(wire.EmptyFolderMaxMessages + 1),
		batch: func(http.ResponseWriter, int) {},
	}
	p, accountID := connectWithMux(t, g.ServeHTTP, nil)

	_, err := p.EmptyFolder(context.Background(), deletedItemsRef(t, accountID))
	var tooLarge *appmail.EmptyFolderTooLargeError
	if !errors.As(err, &tooLarge) || tooLarge.Limit != wire.EmptyFolderMaxMessages || !errors.Is(err, appmail.ErrEmptyFolderTooLarge) {
		t.Fatalf("error = %v, want EmptyFolderTooLargeError with the limit", err)
	}
	if g.batches != 0 {
		t.Fatalf("%d batch(es) were sent for a folder over the budget", g.batches)
	}
	if errors.Is(err, appshared.ErrUnsupportedOperation) {
		t.Fatalf("a refusal for size is not an unsupported operation: %v", err)
	}
}
