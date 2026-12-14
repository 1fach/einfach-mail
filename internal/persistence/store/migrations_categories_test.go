package store_test

import (
	"context"
	"database/sql"
	"fmt"
	"testing"

	"einfach-mail/internal/persistence/store"
)

func TestMigrations_CategoriesSetQueryVersionSeven(t *testing.T) {
	t.Parallel()
	if store.MessageQueryVersion < 7 || store.LatestSchemaVersion < 26 {
		t.Fatalf("versions = (query %d, schema %d), want (at least 7, at least 26)", store.MessageQueryVersion, store.LatestSchemaVersion)
	}
}

// TestMigrations_CategoriesKeepPopulatedSchema25CacheReadableAndForceRescan
// upgrades a populated schema 25 cache. Its rows survive with unknown
// categories, the catalog table starts empty, and every folder restarts as a
// replacement scan so categories fill in without user action.
func TestMigrations_CategoriesKeepPopulatedSchema25CacheReadableAndForceRescan(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	db := openInMemorySQLite(t)
	if err := store.MigrateToVersion(ctx, db, 25); err != nil {
		t.Fatalf("MigrateToVersion(25) failed: %v", err)
	}
	seedSyncedCache(t, db, 6)
	if _, err := db.ExecContext(ctx, `UPDATE mail_messages SET importance = 'high', inference_classification = 'other' WHERE message_id = 'one'`); err != nil {
		t.Fatalf("set cached values failed: %v", err)
	}

	if err := store.ApplySchema(ctx, db); err != nil {
		t.Fatalf("ApplySchema failed: %v", err)
	}
	requireQueryVersionIsLatest(t, db)
	requireRestartedScan(t, db, 1)

	rows, err := db.QueryContext(ctx, `
		SELECT message_id, subject, flag_status, preview, body_content, categories_json, full_sync_generation
		FROM mail_messages ORDER BY message_id`)
	if err != nil {
		t.Fatalf("read migrated messages failed: %v", err)
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		var id, subject string
		var flag, preview, body, categories sql.NullString
		var generation sql.NullInt64
		if err := rows.Scan(&id, &subject, &flag, &preview, &body, &categories, &generation); err != nil {
			t.Fatalf("scan failed: %v", err)
		}
		count++
		if categories.Valid {
			t.Errorf("%s: categories_json = %q, want NULL (unknown) until the rescan", id, categories.String)
		}
		if generation.Valid {
			t.Errorf("%s: full_sync_generation = %d, want NULL so the scan can reconcile it", id, generation.Int64)
		}
		if id == "one" && (subject != "Synthetic one" || flag.String != "flagged" || preview.String != "Opening one" || body.String != "Body one") {
			t.Errorf("message one changed by the migration: %q %v %v %v", subject, flag, preview, body)
		}
	}
	if err := rows.Err(); err != nil || count != 3 {
		t.Fatalf("migrated %d messages (%v), want 3", count, err)
	}

	var importance, classification sql.NullString
	if err := db.QueryRowContext(ctx, `SELECT importance, inference_classification FROM mail_messages WHERE message_id = 'one'`).Scan(&importance, &classification); err != nil ||
		importance.String != "high" || classification.String != "other" {
		t.Errorf("earlier columns of message one = (%v, %v, %v), want them kept", importance, classification, err)
	}
	var catalog int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM mail_master_categories`).Scan(&catalog); err != nil || catalog != 0 {
		t.Errorf("mail_master_categories rows = (%d, %v), want an empty table", catalog, err)
	}
}

func TestMigrations_CategoriesMasterCategoryConstraints(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	db := openInMemorySQLite(t)
	if err := store.ApplySchema(ctx, db); err != nil {
		t.Fatalf("ApplySchema failed: %v", err)
	}
	insert := func(account, id, name, color string, order int) error {
		_, err := db.ExecContext(ctx, `
			INSERT INTO mail_master_categories (account_id, category_id, display_name, color, sort_order)
			VALUES (?1, ?2, ?3, ?4, ?5)`, account, id, name, color, order)
		return err
	}
	colors := []string{"none"}
	for i := 0; i <= 24; i++ {
		colors = append(colors, fmt.Sprintf("preset%d", i))
	}
	for i, color := range colors {
		if err := insert("account", fmt.Sprintf("id-%d", i), "Synthetic", color, i); err != nil {
			t.Errorf("color %q rejected: %v", color, err)
		}
	}
	long := make([]byte, 256)
	for i := range long {
		long[i] = 'a'
	}
	for label, err := range map[string]error{
		"unlisted color":     insert("account", "bad-1", "Synthetic", "preset25", 0),
		"upper color":        insert("account", "bad-2", "Synthetic", "PRESET1", 0),
		"empty color":        insert("account", "bad-3", "Synthetic", "", 0),
		"empty name":         insert("account", "bad-4", "", "none", 0),
		"name too long":      insert("account", "bad-5", string(long), "none", 0),
		"negative order":     insert("account", "bad-6", "Synthetic", "none", -1),
		"duplicate category": insert("account", "id-0", "Synthetic", "none", 0),
	} {
		if err == nil {
			t.Errorf("%s accepted, want the schema to reject it", label)
		}
	}
	if err := insert("account", "id-1-edge", string(long[:255]), "none", 0); err != nil {
		t.Errorf("a 255-character name rejected: %v", err)
	}
	if err := insert("another", "id-0", "Synthetic", "none", 0); err != nil {
		t.Errorf("the same category id under another account rejected: %v", err)
	}
}
