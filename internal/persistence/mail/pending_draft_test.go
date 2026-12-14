package mail_test

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

func TestPendingDraftCreationLifecycleAndReopen(t *testing.T) {
	t.Parallel()

	env := newMailTestEnv(t)
	ctx := context.Background()
	now := time.Date(2030, 1, 7, 10, 0, 0, 123, time.UTC)

	if _, found, err := env.cache.LoadPendingDraftCreation(ctx, env.accountID); err != nil || found {
		t.Fatalf("LoadPendingDraftCreation on an empty cache = (%v, %v), want not found", found, err)
	}
	pending := domainmail.NewPendingDraftCreation(env.accountID, domainmail.NewDraftOperationID(), domainshared.Some("Synthetic subject"), now)
	if err := env.cache.StagePendingDraftCreation(ctx, pending); err != nil {
		t.Fatalf("StagePendingDraftCreation failed: %v", err)
	}
	other := domainmail.NewPendingDraftCreation(env.accountID, domainmail.NewDraftOperationID(), domainshared.None[string](), now)
	if err := env.cache.StagePendingDraftCreation(ctx, other); !errors.Is(err, appmail.ErrDraftCreationAlreadyPending) {
		t.Fatalf("second StagePendingDraftCreation error = %v, want ErrDraftCreationAlreadyPending", err)
	}

	reopened := env.reopen(t)
	loaded, found, err := reopened.LoadPendingDraftCreation(ctx, env.accountID)
	if err != nil || !found {
		t.Fatalf("LoadPendingDraftCreation after reopen = (%v, %v), want found", found, err)
	}
	if loaded.OperationID() != pending.OperationID() || loaded.AccountID() != env.accountID || !loaded.CreatedAt().Equal(now) {
		t.Errorf("loaded marker = %v, want the staged one", loaded)
	}
	if subject, ok := loaded.Subject().Get(); !ok || subject != "Synthetic subject" {
		t.Errorf("loaded subject = %v", loaded.Subject())
	}

	if err := reopened.ClearPendingDraftCreation(ctx, env.accountID, other.OperationID()); !errors.Is(err, appmail.ErrPendingDraftCreationMismatch) {
		t.Fatalf("clear with another operation = %v, want ErrPendingDraftCreationMismatch", err)
	}
	if _, found, _ := reopened.LoadPendingDraftCreation(ctx, env.accountID); !found {
		t.Fatal("a mismatched clear removed the marker")
	}
	if err := reopened.ClearPendingDraftCreation(ctx, env.accountID, pending.OperationID()); err != nil {
		t.Fatalf("ClearPendingDraftCreation failed: %v", err)
	}
	if err := reopened.ClearPendingDraftCreation(ctx, env.accountID, pending.OperationID()); !errors.Is(err, appmail.ErrPendingDraftCreationNotFound) {
		t.Fatalf("clear when absent = %v, want ErrPendingDraftCreationNotFound", err)
	}
	if err := reopened.StagePendingDraftCreation(ctx, other); err != nil {
		t.Fatalf("staging after a clear failed: %v", err)
	}
}

func TestPendingDraftCreationRejectsAnotherAccount(t *testing.T) {
	t.Parallel()

	env := newMailTestEnv(t)
	ctx := context.Background()
	foreign := domainmail.NewPendingDraftCreation(env.otherID, domainmail.NewDraftOperationID(), domainshared.None[string](), time.Now())
	if err := env.cache.StagePendingDraftCreation(ctx, foreign); !errors.Is(err, appshared.ErrCacheAccountMismatch) {
		t.Errorf("Stage for another account = %v, want ErrCacheAccountMismatch", err)
	}
	if _, _, err := env.cache.LoadPendingDraftCreation(ctx, env.otherID); !errors.Is(err, appshared.ErrCacheAccountMismatch) {
		t.Errorf("Load for another account = %v, want ErrCacheAccountMismatch", err)
	}
	if err := env.cache.ClearPendingDraftCreation(ctx, env.otherID, domainmail.NewDraftOperationID()); !errors.Is(err, appshared.ErrCacheAccountMismatch) {
		t.Errorf("Clear for another account = %v, want ErrCacheAccountMismatch", err)
	}
}

func TestPendingDraftCreationStoresNoBodyOrAddress(t *testing.T) {
	t.Parallel()

	env := newMailTestEnv(t)
	ctx := context.Background()
	pending := domainmail.NewPendingDraftCreation(env.accountID, domainmail.NewDraftOperationID(), domainshared.None[string](), time.Now())
	if err := env.cache.StagePendingDraftCreation(ctx, pending); err != nil {
		t.Fatal(err)
	}
	rows, err := env.accountDB.DB().QueryContext(ctx, `PRAGMA table_info(mail_pending_draft_creation)`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var columns []string
	for rows.Next() {
		var cid int
		var name, kind string
		var notNull, pk int
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &kind, &notNull, &dflt, &pk); err != nil {
			t.Fatal(err)
		}
		columns = append(columns, name)
	}
	want := []string{"account_id", "operation_id", "subject", "created_seconds", "created_nanoseconds"}
	if len(columns) != len(want) {
		t.Fatalf("columns = %v, want %v: the marker holds no body and no address", columns, want)
	}
	for index := range want {
		if columns[index] != want[index] {
			t.Fatalf("columns = %v, want %v", columns, want)
		}
	}
}

func TestPendingDraftCreationDamagedRowFailsClosed(t *testing.T) {
	t.Parallel()

	env := newMailTestEnv(t)
	ctx := context.Background()
	pending := domainmail.NewPendingDraftCreation(env.accountID, domainmail.NewDraftOperationID(), domainshared.None[string](), time.Now())
	if err := env.cache.StagePendingDraftCreation(ctx, pending); err != nil {
		t.Fatal(err)
	}
	if _, err := env.accountDB.DB().ExecContext(ctx, `UPDATE mail_pending_draft_creation SET operation_id = 'not-a-uuid'`); err != nil {
		t.Fatal(err)
	}
	if _, _, err := env.cache.LoadPendingDraftCreation(ctx, env.accountID); !errors.Is(err, appshared.ErrCacheInvalidData) {
		t.Fatalf("Load of a damaged marker = %v, want ErrCacheInvalidData", err)
	}
}

func TestPendingSavedDraftSendRoundTripsAndStaysSingleRequest(t *testing.T) {
	t.Parallel()

	env := newMailTestEnv(t)
	ctx := context.Background()
	now := time.Date(2030, 1, 7, 10, 0, 0, 0, time.UTC)
	a, _ := domainmail.ParseRecipient("ada@example.test")
	b, _ := domainmail.ParseRecipient("grace@example.test")
	draftID, _ := domainshared.NewMessageID("saved-draft-1")
	pending, err := domainmail.NewPendingSavedDraft(
		env.accountID, draftID,
		domainmail.SendAttempt{OperationID: domainmail.NewSendOperationID(), CreatedAt: now},
		[]domainmail.Recipient{a, b}, domainshared.Some("Synthetic"),
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := env.cache.StagePendingSend(ctx, pending); err != nil {
		t.Fatalf("StagePendingSend(saved draft) failed: %v", err)
	}
	reopened := env.reopen(t)
	loaded, found, err := reopened.LoadPendingSend(ctx, env.accountID)
	if err != nil || !found {
		t.Fatalf("LoadPendingSend = (%v, %v), want found", found, err)
	}
	if loaded.Target().Kind() != domainmail.SendTargetSavedDraft {
		t.Errorf("kind = %v, want SavedDraft", loaded.Target().Kind())
	}
	if got := loaded.Target().Recipients(); len(got) != 2 || got[0] != a || got[1] != b {
		t.Errorf("recipients = %v, want both addresses in order", got)
	}
	if id, ok := loaded.Phase().DraftID().Get(); !ok || id != draftID || loaded.Phase().Kind() != domainmail.PhaseSendMayHaveDispatched {
		t.Errorf("phase = %v, want SendMayHaveDispatched with the draft ID", loaded.Phase())
	}
	if subject, ok := loaded.Target().Subject().Get(); !ok || subject != "Synthetic" {
		t.Errorf("subject = %v", loaded.Target().Subject())
	}
	// A saved-draft send has one request, so no phase advance is valid.
	ready, _ := loaded.AfterRejectedDraftSend()
	if err := reopened.AdvancePendingSend(ctx, loaded, ready); err == nil {
		t.Error("AdvancePendingSend moved a saved-draft send to another phase")
	}
	if err := reopened.ClearPendingSend(ctx, env.accountID, pending.OperationID()); err != nil {
		t.Fatalf("ClearPendingSend failed: %v", err)
	}
}

func TestDamagedSavedDraftSendRowFailsClosed(t *testing.T) {
	t.Parallel()

	env := newMailTestEnv(t)
	ctx := context.Background()
	a, _ := domainmail.ParseRecipient("ada@example.test")
	draftID, _ := domainshared.NewMessageID("saved-draft-1")
	pending, err := domainmail.NewPendingSavedDraft(env.accountID, draftID,
		domainmail.SendAttempt{OperationID: domainmail.NewSendOperationID(), CreatedAt: time.Now()},
		[]domainmail.Recipient{a}, domainshared.None[string]())
	if err != nil {
		t.Fatal(err)
	}
	if err := env.cache.StagePendingSend(ctx, pending); err != nil {
		t.Fatal(err)
	}
	for name, statement := range map[string]string{
		"not json":        `UPDATE mail_pending_send SET recipients_json = 'ada@example.test'`,
		"an invalid addr": `UPDATE mail_pending_send SET recipients_json = '["not an address"]'`,
		"an empty list":   `UPDATE mail_pending_send SET recipients_json = '[]'`,
	} {
		db := env.accountDB.DB()
		if _, err := db.ExecContext(ctx, statement); err != nil {
			t.Fatalf("%s: damage failed: %v", name, err)
		}
		if _, _, err := env.cache.LoadPendingSend(ctx, env.accountID); err == nil {
			t.Errorf("%s: LoadPendingSend accepted a damaged saved-draft send", name)
		}
	}
}
