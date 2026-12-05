package workspace

import (
	"context"
	"errors"
	"testing"
	"time"

	"einfach-mail/internal/application/applicationtest"
	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

func previewSearchMessage(folder domainmail.FolderReference, id, name, subject string) domainmail.Message {
	from := applicationtest.Must(domainmail.NewMailbox(name+"@example.test", domainshared.Some(name)))
	origin := domainmail.NewMessageOrigin(domainshared.Some(from), domainshared.Some(from))
	meta := domainmail.NewMessageMetadata(origin, time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), domainmail.ReadStateRead).
		WithSubject(domainshared.Some(subject))
	return domainmail.NewMessage(folder, applicationtest.MessageID(id), meta)
}

// The preview cache answers search from its synthetic messages, inside one
// folder, and the preview provider keeps the server search unsupported so the
// view shows its local-only notice.
func TestPreviewCacheSearchesTheSelectedFolderOnly(t *testing.T) {
	account := applicationtest.AccountID("preview-search")
	inbox := applicationtest.FolderRef(account, "inbox")
	other := applicationtest.FolderRef(account, "other")
	cache := &previewSessionCache{
		accountID: account,
		messages: map[domainmail.FolderReference][]domainmail.Message{
			inbox: {
				previewSearchMessage(inbox, "a", "Alice", "Quarterly report"),
				previewSearchMessage(inbox, "b", "Bob", "Lunch plans"),
			},
			other: {previewSearchMessage(other, "c", "Carol", "Quarterly roadmap")},
		},
	}
	query := applicationtest.Must(domainmail.ParseSearchQuery("QUARTERLY"))

	got, err := cache.SearchMessages(context.Background(), inbox, query, appmail.MaxSearchHits)
	if err != nil {
		t.Fatalf("SearchMessages: %v", err)
	}
	if len(got) != 1 || got[0].ID() != applicationtest.MessageID("a") {
		t.Fatalf("hits = %v, want only the inbox message matching the subject", got)
	}
	if limited, _ := cache.SearchMessages(context.Background(), inbox, applicationtest.Must(domainmail.ParseSearchQuery("e")), 1); len(limited) != 1 {
		t.Fatalf("limit 1 returned %d hits", len(limited))
	}

	provider := &previewProvider{}
	_, err = provider.SearchMessages(context.Background(), inbox, query, domainshared.None[appmail.SearchCursor]())
	if !errors.Is(err, appshared.ErrUnsupportedOperation) {
		t.Fatalf("preview provider search error = %v, want ErrUnsupportedOperation", err)
	}
}

// The preview cache folds case the way the SQLite cache does, so the preview
// shows what a real account would.
func TestPreviewCacheSearchFoldsUnicodeCase(t *testing.T) {
	account := applicationtest.AccountID("preview-fold")
	inbox := applicationtest.FolderRef(account, "inbox")
	cache := &previewSessionCache{
		accountID: account,
		messages: map[domainmail.FolderReference][]domainmail.Message{
			inbox: {
				previewSearchMessage(inbox, "a", "Alice", "Treffen im café"),
				previewSearchMessage(inbox, "b", "Bob", "Über Größe"),
				previewSearchMessage(inbox, "c", "Carol", "Hauptstraße 5"),
			},
		},
	}
	for text, want := range map[string]string{
		"CAFÉ":         "message-a",
		"GRÖSSE":       "message-b",
		"ÜBER":         "message-b",
		"STRASSE":      "message-c",
		"hauptstrasse": "message-c",
		"HAUPTSTRAßE":  "message-c",
	} {
		query := applicationtest.Must(domainmail.ParseSearchQuery(text))
		got, err := cache.SearchMessages(context.Background(), inbox, query, appmail.MaxSearchHits)
		if err != nil {
			t.Fatalf("SearchMessages(%q): %v", text, err)
		}
		if len(got) != 1 || got[0].ID().Value() != want {
			t.Errorf("search %q = %v, want only %s", text, got, want)
		}
	}
}
