package store_test

import (
	"context"
	"database/sql"
	"testing"

	"einfach-mail/internal/persistence/store"
)

func TestMigrations_ServerDraftsAreVersionThirtyOneAndQueryVersionEight(t *testing.T) {
	t.Parallel()
	if store.LatestSchemaVersion < 31 || store.MessageQueryVersion < 8 {
		t.Fatalf("versions = (query %d, schema %d), want (at least 8, at least 31)", store.MessageQueryVersion, store.LatestSchemaVersion)
	}
}

func TestMigrations_DraftsFromSchema30KeepRowsAndForceRescan(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	db := openInMemorySQLite(t)
	if err := store.MigrateToVersion(ctx, db, 30); err != nil {
		t.Fatalf("MigrateToVersion(30) failed: %v", err)
	}
	seedSyncedCache(t, db, 7)
	before := map[string]syncCheckpoint{}
	for _, folder := range []string{"inbox", "archive", "empty"} {
		before[folder] = readCheckpoint(t, db, folder)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO mail_pending_send (
			account_id, operation_id, target_kind, recipient, recipients_json, subject,
			source_folder_id, source_message_id, phase, draft_id, created_seconds, created_nanoseconds
		) VALUES
		('a1', 'op-1', 'new_message', 'ada@example.test', NULL, 'Synthetic', NULL, NULL, 'single_request_may_have_dispatched', NULL, 10, 1),
		('a2', 'op-2', 'reply', NULL, NULL, 'Synthetic', 'inbox', 'one', 'single_request_may_have_dispatched', NULL, 11, 2),
		('a3', 'op-3', 'reply_all', NULL, NULL, NULL, 'inbox', 'one', 'draft_ready', 'draft-3', 12, 3),
		('a4', 'op-4', 'forward', NULL, '["ada@example.test"]', NULL, 'inbox', 'one', 'create_may_have_dispatched', NULL, 13, 4)`); err != nil {
		t.Fatalf("insert schema 30 sends failed: %v", err)
	}

	if err := store.ApplySchema(ctx, db); err != nil {
		t.Fatalf("ApplySchema failed: %v", err)
	}
	requireQueryVersionIsLatest(t, db)

	var messages, unknown int
	if err := db.QueryRowContext(ctx, `SELECT count(*), count(*) FILTER (WHERE is_draft IS NULL) FROM mail_messages`).Scan(&messages, &unknown); err != nil || messages != 3 || unknown != 3 {
		t.Errorf("messages = (%d, %d with an unknown draft flag, %v), want 3 and 3", messages, unknown, err)
	}
	var generations int
	if err := db.QueryRowContext(ctx, `SELECT count(full_sync_generation) FROM mail_messages`).Scan(&generations); err != nil || generations != 0 {
		t.Errorf("rows with a scan generation = (%d, %v), want 0 so the scan can reconcile every row", generations, err)
	}
	for folder, was := range before {
		got := readCheckpoint(t, db, folder)
		wantGeneration, wantActive := int64(0), int64(0)
		if folder != "empty" {
			wantGeneration, wantActive = 1, 1
		}
		if got.delta.Valid || got.next.Valid || got.seconds.Valid || got.nanos.Valid ||
			got.generation != wantGeneration || got.act != wantActive || got.revision != was.revision+1 {
			t.Errorf("%s checkpoint = %+v, want cleared links, generation %d, active %d, revision %d",
				folder, got, wantGeneration, wantActive, was.revision+1)
		}
	}

	rows, err := db.QueryContext(ctx, `
		SELECT account_id, target_kind, coalesce(recipient, ''), coalesce(recipients_json, ''), coalesce(phase, ''), coalesce(draft_id, ''),
		       created_seconds, created_nanoseconds
		FROM mail_pending_send ORDER BY account_id`)
	if err != nil {
		t.Fatalf("read sends failed: %v", err)
	}
	defer rows.Close()
	type send struct {
		account, kind, recipient, recipients, phase, draft string
		seconds, nanos                                     int64
	}
	var got []send
	for rows.Next() {
		var s send
		if err := rows.Scan(&s.account, &s.kind, &s.recipient, &s.recipients, &s.phase, &s.draft, &s.seconds, &s.nanos); err != nil {
			t.Fatalf("scan failed: %v", err)
		}
		got = append(got, s)
	}
	want := []send{
		{"a1", "new_message", "ada@example.test", "", "single_request_may_have_dispatched", "", 10, 1},
		{"a2", "reply", "", "", "single_request_may_have_dispatched", "", 11, 2},
		{"a3", "reply_all", "", "", "draft_ready", "draft-3", 12, 3},
		{"a4", "forward", "", `["ada@example.test"]`, "create_may_have_dispatched", "", 13, 4},
	}
	if len(got) != len(want) {
		t.Fatalf("pending sends = %+v, want %+v", got, want)
	}
	for index := range want {
		if got[index] != want[index] {
			t.Errorf("pending send %d = %+v, want %+v", index, got[index], want[index])
		}
	}
}

func TestMigrations_SavedDraftPendingSendConstraints(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	db := openInMemorySQLite(t)
	if err := store.ApplySchema(ctx, db); err != nil {
		t.Fatalf("ApplySchema failed: %v", err)
	}
	insert := func(args ...any) error {
		_, err := db.ExecContext(ctx, `
			INSERT INTO mail_pending_send (
				account_id, operation_id, target_kind, recipient, recipients_json, subject,
				source_folder_id, source_message_id, phase, draft_id, created_seconds, created_nanoseconds
			) VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, 1, 0)`, args...)
		return err
	}
	const recipients = `["ada@example.test"]`
	if err := insert("ok", "op-ok", "saved_draft", nil, recipients, nil, nil, nil, "send_may_have_dispatched", "draft-1"); err != nil {
		t.Fatalf("a valid saved-draft send was refused: %v", err)
	}
	for name, args := range map[string][]any{
		"a single recipient":       {"b1", "op-b1", "saved_draft", "ada@example.test", recipients, nil, nil, nil, "send_may_have_dispatched", "d"},
		"no recipients":            {"b2", "op-b2", "saved_draft", nil, nil, nil, nil, nil, "send_may_have_dispatched", "d"},
		"empty recipients":         {"b3", "op-b3", "saved_draft", nil, "", nil, nil, nil, "send_may_have_dispatched", "d"},
		"a source folder":          {"b4", "op-b4", "saved_draft", nil, recipients, nil, "inbox", nil, "send_may_have_dispatched", "d"},
		"a source message":         {"b5", "op-b5", "saved_draft", nil, recipients, nil, nil, "one", "send_may_have_dispatched", "d"},
		"the draft-ready phase":    {"b6", "op-b6", "saved_draft", nil, recipients, nil, nil, nil, "draft_ready", "d"},
		"the single-request phase": {"b7", "op-b7", "saved_draft", nil, recipients, nil, nil, nil, "single_request_may_have_dispatched", nil},
		"no draft ID":              {"b8", "op-b8", "saved_draft", nil, recipients, nil, nil, nil, "send_may_have_dispatched", nil},
		"an empty draft ID":        {"b9", "op-b9", "saved_draft", nil, recipients, nil, nil, nil, "send_may_have_dispatched", ""},
		"an unknown kind":          {"c1", "op-c1", "draft", nil, recipients, nil, nil, nil, "send_may_have_dispatched", "d"},
	} {
		if err := insert(args...); err == nil {
			t.Errorf("a saved-draft send with %s was accepted", name)
		}
	}
	if err := insert("dup", "op-ok", "saved_draft", nil, recipients, nil, nil, nil, "send_may_have_dispatched", "d"); err == nil {
		t.Error("a second send reused an operation ID")
	}
	if err := insert("ok", "op-two", "saved_draft", nil, recipients, nil, nil, nil, "send_may_have_dispatched", "d"); err == nil {
		t.Error("an account held two pending sends")
	}
}

func TestMigrations_PendingDraftSaveConstraints(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	db := openInMemorySQLite(t)
	if err := store.ApplySchema(ctx, db); err != nil {
		t.Fatalf("ApplySchema failed: %v", err)
	}
	insert := func(account, operation string, nanos int64, phase string, draft any, files int) error {
		_, err := db.ExecContext(ctx, `
			INSERT INTO mail_pending_draft_save (account_id, operation_id, subject, created_seconds, created_nanoseconds, phase, draft_id, has_files)
			VALUES (?1, ?2, NULL, 1, ?3, ?4, ?5, ?6)`, account, operation, nanos, phase, draft, files)
		return err
	}
	if err := insert("a", "op-1", 999_999_999, "create_uncertain", nil, 0); err != nil {
		t.Fatalf("a valid marker was refused: %v", err)
	}
	if err := insert("a2", "op-a2", 0, "step_uncertain", "d1", 1); err != nil {
		t.Fatalf("a marker that names its draft was refused: %v", err)
	}
	if err := insert("a3", "op-a3", 0, "incomplete", "d1", 1); err != nil {
		t.Fatalf("an incomplete marker was refused: %v", err)
	}
	if err := insert("a", "op-2", 0, "create_uncertain", nil, 0); err == nil {
		t.Error("an account held two draft save markers")
	}
	if err := insert("b", "op-1", 0, "create_uncertain", nil, 0); err == nil {
		t.Error("two markers shared an operation ID")
	}
	if err := insert("c", "op-3", 1_000_000_000, "create_uncertain", nil, 0); err == nil {
		t.Error("nanoseconds past 999999999 were accepted")
	}
	if err := insert("d", "op-4", -1, "create_uncertain", nil, 0); err == nil {
		t.Error("negative nanoseconds were accepted")
	}
	for name, args := range map[string]struct {
		phase string
		draft any
		files int
	}{
		"an unknown phase":            {"done", nil, 0},
		"a create with a draft":       {"create_uncertain", "d1", 0},
		"a step with no draft":        {"step_uncertain", nil, 0},
		"an incomplete with no draft": {"incomplete", nil, 1},
		"an empty draft ID":           {"incomplete", "", 1},
		"a files flag past one":       {"incomplete", "d1", 2},
		"a negative files flag":       {"incomplete", "d1", -1},
	} {
		if err := insert("e-"+name, "op-"+name, 0, args.phase, args.draft, args.files); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

func TestMigrations_PendingDraftSaveKeepsAnOldCreationMarker(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	db := openInMemorySQLite(t)
	if err := store.MigrateToVersion(ctx, db, 33); err != nil {
		t.Fatalf("MigrateToVersion(33): %v", err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO mail_pending_draft_creation (account_id, operation_id, subject, created_seconds, created_nanoseconds)
		VALUES ('account', 'op-old', 'Synthetic', 11, 2)`); err != nil {
		t.Fatalf("seed schema 33 marker: %v", err)
	}
	if err := store.ApplySchema(ctx, db); err != nil {
		t.Fatalf("ApplySchema: %v", err)
	}
	var operation, phase string
	var subject sql.NullString
	var draft sql.NullString
	var files, seconds, nanos int64
	if err := db.QueryRowContext(ctx, `
		SELECT operation_id, subject, created_seconds, created_nanoseconds, phase, draft_id, has_files
		FROM mail_pending_draft_save WHERE account_id = 'account'`).Scan(&operation, &subject, &seconds, &nanos, &phase, &draft, &files); err != nil {
		t.Fatalf("read migrated marker: %v", err)
	}
	if operation != "op-old" || subject.String != "Synthetic" || seconds != 11 || nanos != 2 ||
		phase != "create_uncertain" || draft.Valid || files != 0 {
		t.Fatalf("migrated marker = (%q, %q, %d, %d, %q, %v, %d), want the old create as create_uncertain with no draft",
			operation, subject.String, seconds, nanos, phase, draft, files)
	}
	for _, table := range []string{"mail_pending_draft_creation", "mail_pending_draft_creation_v33"} {
		if got := countRows(t, db, `SELECT COUNT(*) FROM sqlite_master WHERE name = '`+table+`'`); got != 0 {
			t.Errorf("table %s survived the migration", table)
		}
	}
}

func TestMigrations_IsDraftConstraint(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	db := openInMemorySQLite(t)
	if err := store.ApplySchema(ctx, db); err != nil {
		t.Fatalf("ApplySchema failed: %v", err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO mail_folders (account_id, folder_id, display_name) VALUES ('account', 'drafts', 'Drafts')`); err != nil {
		t.Fatalf("insert folder failed: %v", err)
	}
	insert := func(id string, value any) error {
		_, err := db.ExecContext(ctx, `
			INSERT INTO mail_messages (account_id, folder_id, message_id, received_seconds, received_nanoseconds, is_read, is_draft)
			VALUES ('account', 'drafts', ?1, 20, 0, 0, ?2)`, id, value)
		return err
	}
	for id, value := range map[string]any{"null": nil, "no": 0, "yes": 1} {
		if err := insert(id, value); err != nil {
			t.Errorf("is_draft %s rejected: %v", id, err)
		}
	}
	for id, value := range map[string]any{"two": 2, "minus": -1, "text": "yes"} {
		if err := insert(id, value); err == nil {
			t.Errorf("is_draft %s accepted", id)
		}
	}
}
