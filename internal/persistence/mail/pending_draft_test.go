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

func TestPendingDraftSaveLifecycleAndReopen(t *testing.T) {
	t.Parallel()

	env := newMailTestEnv(t)
	ctx := context.Background()
	now := time.Date(2030, 1, 7, 10, 0, 0, 123, time.UTC)

	if _, found, err := env.cache.LoadPendingDraftSave(ctx, env.accountID); err != nil || found {
		t.Fatalf("LoadPendingDraftSave on an empty cache = (%v, %v), want not found", found, err)
	}
	pending := domainmail.NewPendingDraftSave(env.accountID, domainmail.NewDraftOperationID(), domainshared.Some("Synthetic subject"), now)
	if err := env.cache.StagePendingDraftSave(ctx, pending); err != nil {
		t.Fatalf("StagePendingDraftSave failed: %v", err)
	}
	other := domainmail.NewPendingDraftSave(env.accountID, domainmail.NewDraftOperationID(), domainshared.None[string](), now)
	if err := env.cache.StagePendingDraftSave(ctx, other); !errors.Is(err, appmail.ErrDraftSaveAlreadyPending) {
		t.Fatalf("second StagePendingDraftSave error = %v, want ErrDraftSaveAlreadyPending", err)
	}

	reopened := env.reopen(t)
	loaded, found, err := reopened.LoadPendingDraftSave(ctx, env.accountID)
	if err != nil || !found {
		t.Fatalf("LoadPendingDraftSave after reopen = (%v, %v), want found", found, err)
	}
	if loaded.OperationID() != pending.OperationID() || loaded.AccountID() != env.accountID || !loaded.CreatedAt().Equal(now) {
		t.Errorf("loaded marker = %v, want the staged one", loaded)
	}
	if subject, ok := loaded.Subject().Get(); !ok || subject != "Synthetic subject" {
		t.Errorf("loaded subject = %v", loaded.Subject())
	}

	if err := reopened.ClearPendingDraftSave(ctx, env.accountID, other.OperationID()); !errors.Is(err, appmail.ErrPendingDraftSaveMismatch) {
		t.Fatalf("clear with another operation = %v, want ErrPendingDraftSaveMismatch", err)
	}
	if _, found, _ := reopened.LoadPendingDraftSave(ctx, env.accountID); !found {
		t.Fatal("a mismatched clear removed the marker")
	}
	if err := reopened.ClearPendingDraftSave(ctx, env.accountID, pending.OperationID()); err != nil {
		t.Fatalf("ClearPendingDraftSave failed: %v", err)
	}
	if err := reopened.ClearPendingDraftSave(ctx, env.accountID, pending.OperationID()); !errors.Is(err, appmail.ErrPendingDraftSaveNotFound) {
		t.Fatalf("clear when absent = %v, want ErrPendingDraftSaveNotFound", err)
	}
	if err := reopened.StagePendingDraftSave(ctx, other); err != nil {
		t.Fatalf("staging after a clear failed: %v", err)
	}
}

func TestPendingDraftSaveAdvancesThroughItsPhasesAndSurvivesReopen(t *testing.T) {
	t.Parallel()

	env := newMailTestEnv(t)
	ctx := context.Background()
	now := time.Date(2030, 1, 7, 10, 0, 0, 0, time.UTC)
	draftID, _ := domainshared.NewMessageID("saved-draft-1")
	created := domainmail.NewPendingDraftSave(env.accountID, domainmail.NewDraftOperationID(), domainshared.Some("Synthetic"), now).WithFiles()

	if err := env.cache.AdvancePendingDraftSave(ctx, created); !errors.Is(err, appmail.ErrPendingDraftSaveNotFound) {
		t.Fatalf("advance with no marker = %v, want ErrPendingDraftSaveNotFound", err)
	}
	if err := env.cache.StagePendingDraftSave(ctx, created); err != nil {
		t.Fatal(err)
	}
	step := created.ForDraft(draftID, true)
	if err := env.cache.AdvancePendingDraftSave(ctx, step); err != nil {
		t.Fatalf("advance to the uncertain step failed: %v", err)
	}
	loaded, found, err := env.reopen(t).LoadPendingDraftSave(ctx, env.accountID)
	if err != nil || !found {
		t.Fatalf("Load after reopen = (%v, %v)", found, err)
	}
	if id, named := loaded.DraftID().Get(); !named || id != draftID || loaded.Phase() != domainmail.DraftSaveStepUncertain || !loaded.HasFiles() {
		t.Fatalf("loaded = (%v, files %v), want the uncertain step on the draft with files", loaded.Phase(), loaded.HasFiles())
	}
	if loaded.OperationID() != created.OperationID() {
		t.Error("an advance changed the operation of the marker")
	}

	incomplete, err := step.Reconciled()
	if err != nil {
		t.Fatal(err)
	}
	if err := env.cache.AdvancePendingDraftSave(ctx, incomplete); err != nil {
		t.Fatalf("advance to incomplete failed: %v", err)
	}
	if again, _, _ := env.cache.LoadPendingDraftSave(ctx, env.accountID); again.Phase() != domainmail.DraftSaveIncomplete {
		t.Fatalf("phase = %v, want incomplete", again.Phase())
	}
	other := domainmail.NewPendingDraftSave(env.accountID, domainmail.NewDraftOperationID(), domainshared.None[string](), now).ForDraft(draftID, true)
	if err := env.cache.AdvancePendingDraftSave(ctx, other); !errors.Is(err, appmail.ErrPendingDraftSaveMismatch) {
		t.Fatalf("advance of another operation = %v, want ErrPendingDraftSaveMismatch", err)
	}
}

func TestPendingDraftSaveRowThatContradictsItsPhaseFailsClosed(t *testing.T) {
	t.Parallel()

	env := newMailTestEnv(t)
	ctx := context.Background()
	pending := domainmail.NewPendingDraftSave(env.accountID, domainmail.NewDraftOperationID(), domainshared.None[string](), time.Now())
	if err := env.cache.StagePendingDraftSave(ctx, pending); err != nil {
		t.Fatal(err)
	}
	// The table's checks refuse this row, so a damaged cache cannot reach the decoder through SQL.
	if _, err := env.accountDB.DB().ExecContext(ctx, `UPDATE mail_pending_draft_save SET phase = 'incomplete'`); err == nil {
		t.Fatal("the cache accepted a draft-less marker in a phase that needs a draft")
	}
	if _, err := env.accountDB.DB().ExecContext(ctx, `UPDATE mail_pending_draft_save SET phase = 'incomplete', draft_id = 'draft-1', has_files = 1`); err != nil {
		t.Fatal(err)
	}
	loaded, found, err := env.cache.LoadPendingDraftSave(ctx, env.accountID)
	if err != nil || !found || loaded.Phase() != domainmail.DraftSaveIncomplete || !loaded.HasFiles() {
		t.Fatalf("Load = (%v, %v, %v), want the incomplete marker with files", loaded.Phase(), found, err)
	}
}

func TestPendingDraftSaveRejectsAnotherAccount(t *testing.T) {
	t.Parallel()

	env := newMailTestEnv(t)
	ctx := context.Background()
	foreign := domainmail.NewPendingDraftSave(env.otherID, domainmail.NewDraftOperationID(), domainshared.None[string](), time.Now())
	if err := env.cache.StagePendingDraftSave(ctx, foreign); !errors.Is(err, appshared.ErrCacheAccountMismatch) {
		t.Errorf("Stage for another account = %v, want ErrCacheAccountMismatch", err)
	}
	if _, _, err := env.cache.LoadPendingDraftSave(ctx, env.otherID); !errors.Is(err, appshared.ErrCacheAccountMismatch) {
		t.Errorf("Load for another account = %v, want ErrCacheAccountMismatch", err)
	}
	if err := env.cache.ClearPendingDraftSave(ctx, env.otherID, domainmail.NewDraftOperationID()); !errors.Is(err, appshared.ErrCacheAccountMismatch) {
		t.Errorf("Clear for another account = %v, want ErrCacheAccountMismatch", err)
	}
}

func TestPendingDraftSaveStoresNoBodyOrAddress(t *testing.T) {
	t.Parallel()

	env := newMailTestEnv(t)
	ctx := context.Background()
	pending := domainmail.NewPendingDraftSave(env.accountID, domainmail.NewDraftOperationID(), domainshared.None[string](), time.Now())
	if err := env.cache.StagePendingDraftSave(ctx, pending); err != nil {
		t.Fatal(err)
	}
	rows, err := env.accountDB.DB().QueryContext(ctx, `PRAGMA table_info(mail_pending_draft_save)`)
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
	want := []string{"account_id", "operation_id", "subject", "created_seconds", "created_nanoseconds", "phase", "draft_id", "has_files"}
	if len(columns) != len(want) {
		t.Fatalf("columns = %v, want %v: the marker holds no body and no address", columns, want)
	}
	for index := range want {
		if columns[index] != want[index] {
			t.Fatalf("columns = %v, want %v", columns, want)
		}
	}
}

func TestPendingDraftSaveDamagedRowFailsClosed(t *testing.T) {
	t.Parallel()

	env := newMailTestEnv(t)
	ctx := context.Background()
	pending := domainmail.NewPendingDraftSave(env.accountID, domainmail.NewDraftOperationID(), domainshared.None[string](), time.Now())
	if err := env.cache.StagePendingDraftSave(ctx, pending); err != nil {
		t.Fatal(err)
	}
	if _, err := env.accountDB.DB().ExecContext(ctx, `UPDATE mail_pending_draft_save SET operation_id = 'not-a-uuid'`); err != nil {
		t.Fatal(err)
	}
	if _, _, err := env.cache.LoadPendingDraftSave(ctx, env.accountID); !errors.Is(err, appshared.ErrCacheInvalidData) {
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
