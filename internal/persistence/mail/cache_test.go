package mail_test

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
	"einfach-mail/internal/persistence/crypto"
	persistmail "einfach-mail/internal/persistence/mail"
	"einfach-mail/internal/persistence/store"
)

type mailTestEnv struct {
	mgr       *store.Manager
	secrets   *crypto.FakeSecretStore
	accountID domainshared.AccountID
	otherID   domainshared.AccountID
	accountDB *store.AccountDB
	cache     *persistmail.Cache
}

func newMailTestEnv(t *testing.T) *mailTestEnv {
	t.Helper()
	secrets := crypto.NewFakeSecretStore()
	mgr, err := store.NewManager(store.Options{
		DataRoot: t.TempDir(),
		Secrets:  secrets,
	})
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}
	accountID := applicationtest.AccountID("mail-primary")
	otherID := applicationtest.AccountID("mail-other")
	db, err := mgr.Open(context.Background(), accountID.Value())
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	cache, err := persistmail.NewCache(db)
	if err != nil {
		_ = db.Close()
		t.Fatalf("NewCache failed: %v", err)
	}
	t.Cleanup(func() {
		_ = db.Close()
	})
	return &mailTestEnv{
		mgr:       mgr,
		secrets:   secrets,
		accountID: accountID,
		otherID:   otherID,
		accountDB: db,
		cache:     cache,
	}
}

func (e *mailTestEnv) reopen(t *testing.T) *persistmail.Cache {
	t.Helper()
	if err := e.accountDB.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	db, err := e.mgr.Open(context.Background(), e.accountID.Value())
	if err != nil {
		t.Fatalf("reopen failed: %v", err)
	}
	cache, err := persistmail.NewCache(db)
	if err != nil {
		_ = db.Close()
		t.Fatalf("NewCache after reopen failed: %v", err)
	}
	e.accountDB = db
	e.cache = cache
	return cache
}

func TestNewCacheRejectsNilDBAndClosedHandleReturnsUnavailable(t *testing.T) {
	t.Parallel()

	if _, err := persistmail.NewCache(nil); !errors.Is(err, appshared.ErrCacheUnavailable) {
		t.Fatalf("NewCache(nil) error = %v, want ErrCacheUnavailable", err)
	}

	env := newMailTestEnv(t)
	if err := env.accountDB.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}

	ctx := context.Background()
	if _, err := env.cache.ListFolders(ctx, env.accountID); !errors.Is(err, appshared.ErrCacheUnavailable) {
		t.Fatalf("ListFolders on closed handle = %v, want ErrCacheUnavailable", err)
	}
	// Account mismatch must still be reported before handle availability.
	if _, err := env.cache.ListFolders(ctx, env.otherID); !errors.Is(err, appshared.ErrCacheAccountMismatch) {
		t.Fatalf("ListFolders with foreign account on closed handle = %v, want ErrCacheAccountMismatch", err)
	}
}

func TestAccountScopeMismatchRejectedAcrossAllMethods(t *testing.T) {
	t.Parallel()

	env := newMailTestEnv(t)
	ctx := context.Background()
	ownFolder := applicationtest.FolderRef(env.accountID, "inbox")
	foreignFolder := applicationtest.FolderRef(env.otherID, "inbox")
	msgID := applicationtest.MessageID("1")
	body := domainmail.NewMessageBody(domainmail.BodyTypeText, "synthetic")
	cutoff := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	state := appmail.InitialSyncState(cutoff)
	link := domainmail.NewDeltaLink("https://example.test/delta")
	page := domainmail.NewDeltaPage(nil, domainmail.CompletedDeltaRound(link))

	recipient, _ := domainmail.ParseRecipient("ada@example.test")
	subject, _ := domainmail.ParseSubject("Synthetic")
	foreignPending := domainmail.NewPendingNewMessage(
		env.otherID,
		domainmail.SendAttempt{OperationID: domainmail.NewSendOperationID(), CreatedAt: cutoff},
		recipient,
		subject,
	)

	checks := []struct {
		name string
		fn   func() error
	}{
		{"ReplaceFolders", func() error { return env.cache.ReplaceFolders(ctx, env.otherID, nil) }},
		{"ReplaceFolders foreign item", func() error {
			return env.cache.ReplaceFolders(ctx, env.accountID, []domainmail.Folder{
				applicationtest.Folder(foreignFolder, domainshared.None[domainmail.FolderKind]()),
			})
		}},
		{"LoadFolderDeltaCursor", func() error {
			_, _, err := env.cache.LoadFolderDeltaCursor(ctx, env.otherID)
			return err
		}},
		{"ClearFolderDeltaCursor", func() error { return env.cache.ClearFolderDeltaCursor(ctx, env.otherID) }},
		{"ReplaceFoldersWithCursor", func() error {
			return env.cache.ReplaceFoldersWithCursor(ctx, env.otherID, nil, domainmail.FolderDeltaCursor{})
		}},
		{"ApplyFolderDelta", func() error {
			return env.cache.ApplyFolderDelta(ctx, env.otherID, nil, nil, domainmail.FolderDeltaCursor{})
		}},
		{"ApplyFolderDelta foreign item", func() error {
			return env.cache.ApplyFolderDelta(ctx, env.accountID, []domainmail.Folder{
				applicationtest.Folder(foreignFolder, domainshared.None[domainmail.FolderKind]()),
			}, nil, domainmail.FolderDeltaCursor{})
		}},
		{"RebaselineFolderUnread", func() error {
			return env.cache.RebaselineFolderUnread(ctx, foreignFolder, domainshared.None[domainmail.UnreadCount]())
		}},
		{"HasUnresolvedFolderKinds", func() error {
			_, err := env.cache.HasUnresolvedFolderKinds(ctx, env.otherID)
			return err
		}},
		{"StoreFolderKinds", func() error {
			return env.cache.StoreFolderKinds(ctx, env.otherID, domainmail.FolderKindResolution{})
		}},
		{"EnsureAccountSyncScope", func() error { return env.cache.EnsureAccountSyncScope(ctx, env.otherID, cutoff) }},
		{"EnsureFolderSyncState", func() error {
			_, err := env.cache.EnsureFolderSyncState(ctx, foreignFolder, cutoff)
			return err
		}},
		{"LoadFolderSyncState", func() error {
			_, _, err := env.cache.LoadFolderSyncState(ctx, foreignFolder)
			return err
		}},
		{"CommitMessageDeltaPage", func() error {
			_, err := env.cache.CommitMessageDeltaPage(ctx, foreignFolder, state, page, cutoff)
			return err
		}},
		{"BeginMessageFullResync", func() error {
			_, err := env.cache.BeginMessageFullResync(ctx, foreignFolder, state, link)
			return err
		}},
		{"ListFolders", func() error { _, err := env.cache.ListFolders(ctx, env.otherID); return err }},
		{"ListMessages", func() error { _, err := env.cache.ListMessages(ctx, foreignFolder); return err }},
		{"ReadMessage", func() error { _, _, err := env.cache.ReadMessage(ctx, foreignFolder, msgID); return err }},
		{"MessageReadState", func() error { _, _, err := env.cache.MessageReadState(ctx, foreignFolder, msgID); return err }},
		{"SetMessageReadState", func() error {
			return env.cache.SetMessageReadState(ctx, foreignFolder, msgID, domainmail.ReadStateRead)
		}},
		{"FolderWriteSyncRequired", func() error {
			_, err := env.cache.FolderWriteSyncRequired(ctx, foreignFolder)
			return err
		}},
		{"RequireFolderWriteSync", func() error { return env.cache.RequireFolderWriteSync(ctx, foreignFolder) }},
		{"ClearFolderWriteSyncRequirement", func() error {
			return env.cache.ClearFolderWriteSyncRequirement(ctx, foreignFolder)
		}},
		{"SetMessageFollowUpFlagStatus", func() error {
			return env.cache.SetMessageFollowUpFlagStatus(ctx, foreignFolder, msgID, domainmail.FollowUpFlagged)
		}},
		{"MoveCachedMessage foreign source", func() error {
			return env.cache.MoveCachedMessage(ctx, foreignFolder, ownFolder, msgID, msgID)
		}},
		{"MoveCachedMessage foreign dest", func() error {
			return env.cache.MoveCachedMessage(ctx, ownFolder, foreignFolder, msgID, msgID)
		}},
		{"CopyCachedMessage foreign source", func() error {
			return env.cache.CopyCachedMessage(ctx, foreignFolder, ownFolder, msgID, applicationtest.MessageID("2"))
		}},
		{"CopyCachedMessage foreign dest", func() error {
			return env.cache.CopyCachedMessage(ctx, ownFolder, foreignFolder, msgID, applicationtest.MessageID("2"))
		}},
		{"StoreMessageBody", func() error { return env.cache.StoreMessageBody(ctx, foreignFolder, msgID, body) }},
		{"LoadPendingSend", func() error { _, _, err := env.cache.LoadPendingSend(ctx, env.otherID); return err }},
		{"StagePendingSend", func() error { return env.cache.StagePendingSend(ctx, foreignPending) }},
		{"AdvancePendingSend", func() error {
			return env.cache.AdvancePendingSend(ctx, foreignPending, foreignPending)
		}},
		{"ClearPendingSend", func() error {
			return env.cache.ClearPendingSend(ctx, env.otherID, domainmail.NewSendOperationID())
		}},
	}

	for _, tc := range checks {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.fn(); !errors.Is(err, appshared.ErrCacheAccountMismatch) {
				t.Fatalf("%s error = %v, want ErrCacheAccountMismatch", tc.name, err)
			}
		})
	}
}
