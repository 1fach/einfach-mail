package provider_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/msgraph/provider"
)

func folderRef(t *testing.T, accountID shared.AccountID, id string) domainmail.FolderReference {
	t.Helper()
	folderID, err := shared.NewFolderID(id)
	if err != nil {
		t.Fatal(err)
	}
	return domainmail.NewFolderReference(accountID, folderID)
}

func decodeJSON(r *http.Request, into any) error { return json.NewDecoder(r.Body).Decode(into) }

func dropConnection(w http.ResponseWriter) {
	conn, _, err := w.(http.Hijacker).Hijack()
	if err != nil {
		panic(err)
	}
	_ = conn.Close()
}

// Reviewer follow-up on PR #605: Rename needs its own synthetic connection-drop
// test. The write is sent once, reported unknown, and never replayed.
func TestProvider_RenameFolderConnectionDropIsUnknownAndNeverReplayed(t *testing.T) {
	t.Parallel()
	var patches atomic.Int32
	p, accountID := connectWithMux(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPatch && r.URL.Path == "/v1.0/me/mailFolders/folder-1" {
			patches.Add(1)
			dropConnection(w)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}, nil)
	name, _ := domainmail.NewFolderDisplayName("Renamed")
	folder, parent := folderRef(t, accountID, "folder-1"), folderRef(t, accountID, "parent-1")

	_, err := p.RenameFolder(context.Background(), accountID, appmail.FolderRenameRequest{Folder: folder, DisplayName: name}, parent)
	if !errors.Is(err, appmail.ErrFolderWriteOutcomeUnknown) {
		t.Fatalf("RenameFolder after a dropped connection = %v, want ErrFolderWriteOutcomeUnknown", err)
	}
	if got := patches.Load(); got != 1 {
		t.Fatalf("PATCH sent %d times, want exactly 1 and no replay", got)
	}
}

// Reviewer follow-up on PR #612: Move needs a synthetic connection-close
// regression test asserting FolderWriteOutcomeUnknown and exactly one POST.
func TestProvider_MoveFolderConnectionDropIsUnknownAndNeverReplayed(t *testing.T) {
	t.Parallel()
	var posts atomic.Int32
	p, accountID := connectWithMux(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/v1.0/me/mailFolders/folder-1/move" {
			posts.Add(1)
			dropConnection(w)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}, nil)
	folder, destination := folderRef(t, accountID, "folder-1"), folderRef(t, accountID, "dest-1")

	_, err := p.MoveFolder(context.Background(), accountID, appmail.FolderMoveRequest{Folder: folder, Destination: destination})
	if !errors.Is(err, appmail.ErrFolderWriteOutcomeUnknown) {
		t.Fatalf("MoveFolder after a dropped connection = %v, want ErrFolderWriteOutcomeUnknown", err)
	}
	if got := posts.Load(); got != 1 {
		t.Fatalf("POST sent %d times, want exactly 1 and no replay", got)
	}
}

func TestProvider_MoveFolderConfirmsOn200And201(t *testing.T) {
	t.Parallel()
	for _, status := range []int{http.StatusOK, http.StatusCreated} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			t.Parallel()
			var posts atomic.Int32
			p, accountID := connectWithMux(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost && r.URL.Path == "/v1.0/me/mailFolders/folder-1/move" {
					posts.Add(1)
					w.WriteHeader(status)
					_, _ = w.Write([]byte(`{"id":"folder-1","parentFolderId":"dest-1"}`))
					return
				}
				w.WriteHeader(http.StatusNotFound)
			}, nil)

			moved, err := p.MoveFolder(context.Background(), accountID, appmail.FolderMoveRequest{
				Folder:      folderRef(t, accountID, "folder-1"),
				Destination: folderRef(t, accountID, "dest-1"),
			})
			if err != nil || moved.FolderID().Value() != "folder-1" {
				t.Fatalf("MoveFolder() = %v, %v, want folder-1 confirmed", moved, err)
			}
			if got := posts.Load(); got != 1 {
				t.Fatalf("POST sent %d times, want exactly 1", got)
			}
		})
	}
}

// deleteFolderFixture serves Deleted Items resolution and POST /move for
// folder-1, counting every request so a test can prove what was sent.
type deleteFolderFixture struct {
	p         *provider.Provider
	accountID shared.AccountID
	tokens    atomic.Int32
	lookups   atomic.Int32
	moves     atomic.Int32
	deletes   atomic.Int32
}

// lookup and move receive the 1-based count of requests of their kind.
func newDeleteFolderFixture(
	t *testing.T,
	lookup func(w http.ResponseWriter, n int32),
	move func(w http.ResponseWriter, n int32),
) *deleteFolderFixture {
	t.Helper()
	f := &deleteFolderFixture{}
	_, p := newTestProvider(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/organizations/oauth2/v2.0/token":
			n := f.tokens.Add(1)
			_, _ = fmt.Fprintf(w, `{"token_type":"Bearer","expires_in":3600,"access_token":"tok-%d","refresh_token":"rt-1"}`, n)
		case r.Method == http.MethodGet && r.URL.Path == "/v1.0/me":
			_, _ = w.Write([]byte(`{"id":"account-del","displayName":"Delete User"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1.0/me/mailFolders/deleteditems":
			lookup(w, f.lookups.Add(1))
		case r.Method == http.MethodPost && r.URL.Path == "/v1.0/me/mailFolders/folder-1/move":
			var body map[string]string
			if err := decodeJSON(r, &body); err != nil || body["destinationId"] != "deleted-1" || len(body) != 1 {
				t.Errorf("move body = %v, %v, want only destinationId=deleted-1", body, err)
			}
			move(w, f.moves.Add(1))
		case r.Method == http.MethodDelete:
			f.deletes.Add(1)
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}), testProviderOpts{browser: completeCallbackBrowser("code-del", nil)})
	f.p = p
	f.accountID = connectTestAccount(t, p).Profile.ID()
	return f
}

func (f *deleteFolderFixture) deleteFolder(t *testing.T, id string) error {
	t.Helper()
	return f.p.DeleteFolder(context.Background(), f.accountID, folderRef(t, f.accountID, id))
}

func deletedItemsFound(w http.ResponseWriter, _ int32) {
	_, _ = w.Write([]byte(`{"id":"deleted-1","displayName":"Deleted Items","isHidden":false}`))
}

func lookupStatus(status int) func(http.ResponseWriter, int32) {
	return func(w http.ResponseWriter, _ int32) { w.WriteHeader(status) }
}

func moveStatus(status int) func(http.ResponseWriter, int32) {
	return func(w http.ResponseWriter, _ int32) { w.WriteHeader(status) }
}

func moveConfirmed(status int) func(http.ResponseWriter, int32) {
	return func(w http.ResponseWriter, _ int32) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"id":"folder-1","parentFolderId":"deleted-1"}`))
	}
}

func (f *deleteFolderFixture) requireCounts(t *testing.T, lookups, moves int32) {
	t.Helper()
	if got := f.lookups.Load(); got != lookups {
		t.Fatalf("Deleted Items lookups = %d, want %d", got, lookups)
	}
	if got := f.moves.Load(); got != moves {
		t.Fatalf("POST /move sent %d times, want %d", got, moves)
	}
	if got := f.deletes.Load(); got != 0 {
		t.Fatalf("DELETE sent %d times, want never", got)
	}
}

func TestProvider_DeleteFolderMovesToDeletedItemsOnce(t *testing.T) {
	t.Parallel()
	for _, status := range []int{http.StatusOK, http.StatusCreated} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			t.Parallel()
			f := newDeleteFolderFixture(t, deletedItemsFound, moveConfirmed(status))
			if err := f.deleteFolder(t, "folder-1"); err != nil {
				t.Fatalf("DeleteFolder() = %v, want nil", err)
			}
			f.requireCounts(t, 1, 1)
		})
	}
}

func TestProvider_DeleteFolderMoveAnswersAreUnknownAndSentOnce(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		respond func(w http.ResponseWriter, n int32)
	}{
		{"bad request", moveStatus(http.StatusBadRequest)},
		{"missing folder", moveStatus(http.StatusNotFound)},
		{"request timeout", moveStatus(http.StatusRequestTimeout)},
		{"conflict", moveStatus(http.StatusConflict)},
		{"rate limited", func(w http.ResponseWriter, _ int32) {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
		}},
		{"server error", moveStatus(http.StatusInternalServerError)},
		{"service unavailable", moveStatus(http.StatusServiceUnavailable)},
		{"accepted", moveStatus(http.StatusAccepted)},
		{"no content", moveStatus(http.StatusNoContent)},
		{"redirect", moveStatus(http.StatusFound)},
		{"mismatched parent", func(w http.ResponseWriter, _ int32) {
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"folder-1","parentFolderId":"elsewhere"}`))
		}},
		{"missing parent", func(w http.ResponseWriter, _ int32) {
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"folder-1"}`))
		}},
		{"malformed JSON", func(w http.ResponseWriter, _ int32) {
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{`))
		}},
		{"dropped connection", func(w http.ResponseWriter, _ int32) { dropConnection(w) }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			f := newDeleteFolderFixture(t, deletedItemsFound, test.respond)
			if err := f.deleteFolder(t, "folder-1"); !errors.Is(err, appmail.ErrFolderWriteOutcomeUnknown) {
				t.Fatalf("DeleteFolder() = %v, want ErrFolderWriteOutcomeUnknown", err)
			}
			f.requireCounts(t, 1, 1)
		})
	}
}

func TestProvider_DeleteFolderRefusesWithoutSendingAMove(t *testing.T) {
	t.Parallel()
	neverMoved := moveStatus(http.StatusInternalServerError)
	t.Run("Deleted Items is unavailable", func(t *testing.T) {
		t.Parallel()
		f := newDeleteFolderFixture(t, lookupStatus(http.StatusNotFound), neverMoved)
		err := f.deleteFolder(t, "folder-1")
		var wellKnown *appmail.WellKnownFolderError
		if !errors.As(err, &wellKnown) || wellKnown.Kind != domainmail.FolderKindDeletedItems || !errors.Is(err, appmail.ErrWellKnownFolderUnavailable) {
			t.Fatalf("DeleteFolder() = %v, want a Deleted Items unavailable error", err)
		}
		f.requireCounts(t, 1, 0)
	})
	t.Run("Deleted Items itself", func(t *testing.T) {
		t.Parallel()
		f := newDeleteFolderFixture(t, deletedItemsFound, neverMoved)
		if err := f.deleteFolder(t, "deleted-1"); !errors.Is(err, appmail.ErrWellKnownFolder) {
			t.Fatalf("DeleteFolder(Deleted Items) = %v, want ErrWellKnownFolder", err)
		}
		f.requireCounts(t, 1, 0)
	})
	t.Run("Deleted Items lookup is denied", func(t *testing.T) {
		t.Parallel()
		f := newDeleteFolderFixture(t, lookupStatus(http.StatusForbidden), neverMoved)
		if err := f.deleteFolder(t, "folder-1"); !errors.Is(err, appshared.ErrAccessDenied) {
			t.Fatalf("DeleteFolder() = %v, want ErrAccessDenied", err)
		}
		f.requireCounts(t, 1, 0)
	})
}

func TestProvider_DeleteFolderRejectedLookupTokenInvalidatesAndNextCallRefreshes(t *testing.T) {
	t.Parallel()
	f := newDeleteFolderFixture(t, func(w http.ResponseWriter, n int32) {
		if n == 1 {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		deletedItemsFound(w, n)
	}, moveConfirmed(http.StatusCreated))

	if err := f.deleteFolder(t, "folder-1"); !errors.Is(err, appshared.ErrSignInRequired) {
		t.Fatalf("DeleteFolder() with a rejected token = %v, want ErrSignInRequired", err)
	}
	f.requireCounts(t, 1, 0)
	if err := f.deleteFolder(t, "folder-1"); err != nil {
		t.Fatalf("DeleteFolder() after the refresh = %v", err)
	}
	f.requireCounts(t, 2, 1)
	if got := f.tokens.Load(); got != 2 {
		t.Fatalf("token requests = %d, want 2 (the rejected token was dropped)", got)
	}
}

func TestProvider_DeleteFolderMoveAuthFailureIsUnknownDropsTheTokenAndNextCallRefreshes(t *testing.T) {
	t.Parallel()
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			t.Parallel()
			f := newDeleteFolderFixture(t, deletedItemsFound, func(w http.ResponseWriter, n int32) {
				if n == 1 {
					w.WriteHeader(status)
					return
				}
				moveConfirmed(http.StatusCreated)(w, n)
			})

			if err := f.deleteFolder(t, "folder-1"); !errors.Is(err, appmail.ErrFolderWriteOutcomeUnknown) {
				t.Fatalf("DeleteFolder() = %v, want ErrFolderWriteOutcomeUnknown", err)
			}
			f.requireCounts(t, 1, 1)
			if err := f.deleteFolder(t, "folder-1"); err != nil {
				t.Fatalf("DeleteFolder() after the refresh = %v", err)
			}
			f.requireCounts(t, 2, 2)
			if got := f.tokens.Load(); got != 2 {
				t.Fatalf("token requests = %d, want 2 (the rejected token was dropped)", got)
			}
		})
	}
}

func TestProvider_DeleteFolderWithoutASessionIsAnAccountMismatchAndSendsNothing(t *testing.T) {
	t.Parallel()
	var requests atomic.Int32
	p, _ := connectWithMux(t, func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusNotFound)
	}, nil)
	stranger, err := shared.NewAccountID("never-connected")
	if err != nil {
		t.Fatal(err)
	}

	if err := p.DeleteFolder(context.Background(), stranger, folderRef(t, stranger, "folder-1")); !errors.Is(err, appshared.ErrAccountMismatch) {
		t.Fatalf("DeleteFolder() without a session = %v, want ErrAccountMismatch", err)
	}
	if got := requests.Load(); got != 0 {
		t.Fatalf("a refused delete reached the server %d times", got)
	}
}

func TestProvider_DeleteFolderAfterCloseIsUnavailableAndSendsNothing(t *testing.T) {
	t.Parallel()
	f := newDeleteFolderFixture(t, deletedItemsFound, moveConfirmed(http.StatusCreated))
	if err := f.p.Close(); err != nil {
		t.Fatalf("Close() = %v", err)
	}
	if err := f.deleteFolder(t, "folder-1"); !errors.Is(err, appshared.ErrServiceUnavailable) {
		t.Fatalf("DeleteFolder() after Close = %v, want ErrServiceUnavailable", err)
	}
	f.requireCounts(t, 0, 0)
}

func TestProvider_DeleteFolderWithAnUnusableReferenceSendsNoMove(t *testing.T) {
	t.Parallel()
	f := newDeleteFolderFixture(t, deletedItemsFound, moveStatus(http.StatusInternalServerError))
	unusable := domainmail.NewFolderReference(f.accountID, shared.FolderID{})
	if err := f.p.DeleteFolder(context.Background(), f.accountID, unusable); !errors.Is(err, appshared.ErrInvalidResponse) {
		t.Fatalf("DeleteFolder(unusable) = %v, want ErrInvalidResponse", err)
	}
	f.requireCounts(t, 1, 0)
}

func TestProvider_FolderManagementRefusesAnotherAccountBeforeAnyRequest(t *testing.T) {
	t.Parallel()
	var requests atomic.Int32
	p, accountID := connectWithMux(t, func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusNotFound)
	}, nil)
	other, err := shared.NewAccountID("another-account")
	if err != nil {
		t.Fatal(err)
	}
	foreign := folderRef(t, other, "folder-1")
	own := folderRef(t, accountID, "folder-1")

	if err := p.DeleteFolder(context.Background(), accountID, foreign); !errors.Is(err, appshared.ErrAccountMismatch) {
		t.Fatalf("DeleteFolder(foreign) = %v", err)
	}
	if _, err := p.EmptyFolderToDeletedItems(context.Background(), own, foreign); !errors.Is(err, appshared.ErrAccountMismatch) {
		t.Fatalf("EmptyFolderToDeletedItems(foreign destination) = %v", err)
	}
	if requests.Load() != 0 {
		t.Fatalf("a refused request reached the server %d times", requests.Load())
	}
}

func TestProvider_EmptyFolderToDeletedItemsReportsCountsAndNeverRetries(t *testing.T) {
	t.Parallel()
	type scenario struct {
		name    string
		list    string
		batch   func(w http.ResponseWriter, subIDs []string)
		check   func(t *testing.T, report appmail.EmptyFolderReport, err error)
		batches int32
	}
	allCreated := func(w http.ResponseWriter, subIDs []string) {
		parts := make([]string, 0, len(subIDs))
		for _, id := range subIDs {
			parts = append(parts, fmt.Sprintf(`{"id":%q,"status":201}`, id))
		}
		_, _ = fmt.Fprintf(w, `{"responses":[%s]}`, strings.Join(parts, ","))
	}
	scenarios := []scenario{
		{
			name: "an empty folder needs no write",
			list: `{"value":[]}`,
			check: func(t *testing.T, report appmail.EmptyFolderReport, err error) {
				if err != nil || report.Kind() != appmail.EmptyFolderNothing {
					t.Fatalf("report = %+v, %v, want nothing to empty", report, err)
				}
			},
		},
		{
			name:    "every message moved",
			list:    `{"value":[{"id":"m1","isRead":true},{"id":"m2","isRead":false,"isReadReceiptRequested":false}]}`,
			batch:   func(w http.ResponseWriter, subIDs []string) { allCreated(w, subIDs) },
			batches: 1,
			check: func(t *testing.T, report appmail.EmptyFolderReport, err error) {
				if err != nil || report.Kind() != appmail.EmptyFolderItems || report.Counts().Deleted() != 2 || report.Counts().Total() != 2 {
					t.Fatalf("report = %+v, %v, want two moved", report, err)
				}
			},
		},
		{
			name: "an unread message that asks for a receipt is refused before any write",
			list: `{"value":[{"id":"m1","isRead":false,"isReadReceiptRequested":true}]}`,
			check: func(t *testing.T, _ appmail.EmptyFolderReport, err error) {
				if !errors.Is(err, appmail.ErrReadReceiptRisk) {
					t.Fatalf("err = %v, want ErrReadReceiptRisk", err)
				}
			},
		},
		{
			name:    "a failed sub-request is counted and the run stops",
			list:    `{"value":[{"id":"m1","isRead":true},{"id":"m2","isRead":true}]}`,
			batches: 1,
			batch: func(w http.ResponseWriter, subIDs []string) {
				_, _ = fmt.Fprintf(w, `{"responses":[{"id":%q,"status":201},{"id":%q,"status":503}]}`, subIDs[0], subIDs[1])
			},
			check: func(t *testing.T, report appmail.EmptyFolderReport, err error) {
				counts := report.Counts()
				if err != nil || counts.Deleted() != 1 || counts.Uncertain() != 1 || counts.Total() != 2 {
					t.Fatalf("report = %+v, %v, want one moved and one uncertain", report, err)
				}
			},
		},
		{
			name:    "a lost connection is uncertain, not an error, and is never replayed",
			list:    `{"value":[{"id":"m1","isRead":true}]}`,
			batches: 1,
			batch:   func(w http.ResponseWriter, _ []string) { dropConnection(w) },
			check: func(t *testing.T, report appmail.EmptyFolderReport, err error) {
				if err != nil || report.Counts().Uncertain() != 1 || report.Counts().Deleted() != 0 {
					t.Fatalf("report = %+v, %v, want one uncertain", report, err)
				}
			},
		},
	}
	for _, sc := range scenarios {
		t.Run(sc.name, func(t *testing.T) {
			t.Parallel()
			var batches atomic.Int32
			p, accountID := connectWithMux(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch {
				case r.Method == http.MethodGet && r.URL.Path == "/v1.0/me/mailFolders/folder-1/messages":
					_, _ = w.Write([]byte(sc.list))
				case r.Method == http.MethodPost && r.URL.Path == "/v1.0/$batch":
					batches.Add(1)
					var req struct {
						Requests []struct {
							ID string `json:"id"`
						} `json:"requests"`
					}
					if err := decodeJSON(r, &req); err != nil {
						t.Errorf("decode batch: %v", err)
					}
					subIDs := make([]string, 0, len(req.Requests))
					for _, sub := range req.Requests {
						subIDs = append(subIDs, sub.ID)
					}
					sc.batch(w, subIDs)
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			}, nil)
			report, err := p.EmptyFolderToDeletedItems(context.Background(), folderRef(t, accountID, "folder-1"), folderRef(t, accountID, "deleteditems"))
			sc.check(t, report, err)
			if got := batches.Load(); got != sc.batches {
				t.Fatalf("batches sent = %d, want %d", got, sc.batches)
			}
		})
	}
}

func TestProvider_EmptyFolderToDeletedItemsRefusesAFolderOverTheLimit(t *testing.T) {
	t.Parallel()
	var batches atomic.Int32
	p, accountID := connectWithMux(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1.0/me/mailFolders/folder-1/messages":
			items := make([]string, 0, 100)
			page := 0
			if token := r.URL.Query().Get("$skiptoken"); token != "" {
				_, _ = fmt.Sscanf(token, "p%d", &page)
			}
			for i := 0; i < 100; i++ {
				items = append(items, fmt.Sprintf(`{"id":"m-%d-%d","isRead":true}`, page, i))
			}
			_, _ = fmt.Fprintf(w, `{"value":[%s],"@odata.nextLink":"https://%s%s?$skiptoken=p%d"}`,
				strings.Join(items, ","), r.Host, r.URL.Path, page+1)
		case r.Method == http.MethodPost && r.URL.Path == "/v1.0/$batch":
			batches.Add(1)
			w.WriteHeader(http.StatusInternalServerError)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}, nil)

	_, err := p.EmptyFolderToDeletedItems(context.Background(), folderRef(t, accountID, "folder-1"), folderRef(t, accountID, "deleteditems"))
	var tooLarge *appmail.EmptyFolderTooLargeError
	if !errors.As(err, &tooLarge) || tooLarge.Limit != 5000 {
		t.Fatalf("err = %v, want EmptyFolderTooLargeError with limit 5000", err)
	}
	if batches.Load() != 0 {
		t.Fatalf("%d batches were sent for a refused folder", batches.Load())
	}
}

func TestProvider_EmptyFolderToDeletedItemsListingAuthFailureDropsTheToken(t *testing.T) {
	t.Parallel()
	var tokenCalls, listings, batches atomic.Int32
	_, p := newTestProvider(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/organizations/oauth2/v2.0/token":
			n := tokenCalls.Add(1)
			_, _ = w.Write([]byte(`{"token_type":"Bearer","expires_in":3600,"access_token":"tok-` + string(rune('0'+n)) + `","refresh_token":"rt-1"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1.0/me":
			_, _ = w.Write([]byte(`{"id":"account-empty","displayName":"Empty User"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1.0/me/mailFolders/folder-1/messages":
			listings.Add(1)
			w.WriteHeader(http.StatusUnauthorized)
		case r.Method == http.MethodPost && r.URL.Path == "/v1.0/$batch":
			batches.Add(1)
			w.WriteHeader(http.StatusNotFound)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}), testProviderOpts{browser: completeCallbackBrowser("code-empty", nil)})
	accountID := connectTestAccount(t, p).Profile.ID()
	tokensAfterConnect := tokenCalls.Load()

	for run := 1; run <= 2; run++ {
		if _, err := p.EmptyFolderToDeletedItems(context.Background(), folderRef(t, accountID, "folder-1"), folderRef(t, accountID, "deleteditems")); err == nil {
			t.Fatalf("run %d: a rejected listing must fail the empty", run)
		}
	}
	if got := tokenCalls.Load() - tokensAfterConnect; got != 1 {
		t.Fatalf("token requests after connect = %d, want 1 (the second run needs a new token because the first was rejected)", got)
	}
	if listings.Load() != 2 || batches.Load() != 0 {
		t.Fatalf("listings = %d, batches = %d, want 2 and 0: nothing may be moved or retried", listings.Load(), batches.Load())
	}
}

func TestProvider_EmptyFolderToDeletedItemsBatchAuthFailureDropsTheToken(t *testing.T) {
	t.Parallel()
	var tokenCalls, batches atomic.Int32
	_, p := newTestProvider(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/organizations/oauth2/v2.0/token":
			n := tokenCalls.Add(1)
			_, _ = w.Write([]byte(`{"token_type":"Bearer","expires_in":3600,"access_token":"tok-` + string(rune('0'+n)) + `","refresh_token":"rt-1"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1.0/me":
			_, _ = w.Write([]byte(`{"id":"account-empty","displayName":"Empty User"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1.0/me/mailFolders/folder-1/messages":
			_, _ = w.Write([]byte(`{"value":[{"id":"m1","isRead":true}]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v1.0/$batch":
			batches.Add(1)
			w.WriteHeader(http.StatusUnauthorized)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}), testProviderOpts{browser: completeCallbackBrowser("code-empty", nil)})
	accountID := connectTestAccount(t, p).Profile.ID()

	report, err := p.EmptyFolderToDeletedItems(context.Background(), folderRef(t, accountID, "folder-1"), folderRef(t, accountID, "deleteditems"))
	if err != nil || report.Counts().Uncertain() != 1 {
		t.Fatalf("report = %+v, %v, want one uncertain message", report, err)
	}
	if _, err := p.EmptyFolderToDeletedItems(context.Background(), folderRef(t, accountID, "folder-1"), folderRef(t, accountID, "deleteditems")); err != nil {
		t.Fatalf("second run error = %v", err)
	}
	if tokenCalls.Load() != 2 {
		t.Fatalf("token requests = %d, want 2 (the rejected token was dropped)", tokenCalls.Load())
	}
	if batches.Load() != 2 {
		t.Fatalf("batches = %d, want one per run", batches.Load())
	}
}
