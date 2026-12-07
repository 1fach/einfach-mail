package mail_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"einfach-mail/internal/application/applicationtest"
	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

type categoriesOption = domainshared.Option[[]domainmail.CategoryName]

func categoryNames(t *testing.T, raws ...string) []domainmail.CategoryName {
	t.Helper()
	list := make([]domainmail.CategoryName, 0, len(raws))
	for _, raw := range raws {
		name, err := domainmail.ParseCategoryName(raw)
		if err != nil {
			t.Fatalf("synthetic category %q: %v", raw, err)
		}
		list = append(list, name)
	}
	return list
}

func someCategories(t *testing.T, raws ...string) categoriesOption {
	t.Helper()
	return domainshared.Some(categoryNames(t, raws...))
}

func unknownCategories() categoriesOption { return domainshared.None[[]domainmail.CategoryName]() }

// describeCategories renders an option for comparison: "unknown" or "[a,b]".
func describeCategories(option categoriesOption) string {
	list, known := option.Get()
	if !known {
		return "unknown"
	}
	raws := make([]string, 0, len(list))
	for _, name := range list {
		raws = append(raws, name.Value())
	}
	return "[" + strings.Join(raws, ",") + "]"
}

func masterCategory(t *testing.T, id, name string, color domainmail.CategoryColor) domainmail.MasterCategory {
	t.Helper()
	category, err := domainmail.NewMasterCategory(id, categoryNames(t, name)[0], color)
	if err != nil {
		t.Fatalf("synthetic master category: %v", err)
	}
	return category
}

func describeCatalog(categories []domainmail.MasterCategory) string {
	parts := make([]string, 0, len(categories))
	for _, category := range categories {
		parts = append(parts, fmt.Sprintf("%s:%s:%s", category.ID(), category.DisplayName().Value(), category.Color()))
	}
	return strings.Join(parts, "|")
}

// upsertWithCategories builds a complete upsert whose categories are set to
// value, or left unset when value is nil.
func upsertWithCategories(id domainshared.MessageID, received time.Time, value *categoriesOption) domainmail.DeltaChange {
	change := makeUpsert(id, "Synthetic subject", received, domainmail.ReadStateUnread, "")
	patch, _ := change.Upsert()
	if value != nil {
		patch.SetCategories(*value)
	}
	return domainmail.NewUpsertChange(id, patch)
}

func optionalCategories(value categoriesOption) *categoriesOption { return &value }

func TestMasterCategoriesRoundTripInProviderOrderAndReplaceWholesale(t *testing.T) {
	t.Parallel()

	env := newMailTestEnv(t)
	ctx := context.Background()
	if got, err := env.cache.ListMasterCategories(ctx, env.accountID); err != nil || len(got) != 0 {
		t.Fatalf("a new cache lists %v, %v; want an empty catalog", got, err)
	}

	first := []domainmail.MasterCategory{
		masterCategory(t, "id-z", "Zulu", domainmail.CategoryColorPreset24),
		masterCategory(t, "id-a", "Alpha", domainmail.CategoryColorNone),
		masterCategory(t, "id-m", "Mike", domainmail.CategoryColorPreset0),
	}
	if err := env.cache.ReplaceMasterCategories(ctx, env.accountID, first); err != nil {
		t.Fatalf("ReplaceMasterCategories failed: %v", err)
	}
	want := "id-z:Zulu:preset24|id-a:Alpha:none|id-m:Mike:preset0"
	check := func(label, want string) {
		t.Helper()
		got, err := env.cache.ListMasterCategories(ctx, env.accountID)
		if err != nil || describeCatalog(got) != want {
			t.Fatalf("%s: catalog = %q, %v; want %q", label, describeCatalog(got), err, want)
		}
	}
	check("after the first replace", want)

	env.reopen(t)
	check("after reopening the encrypted cache", want)

	second := []domainmail.MasterCategory{
		masterCategory(t, "id-a", "Alpha Renamed", domainmail.CategoryColorPreset3),
		masterCategory(t, "id-n", "November", domainmail.CategoryColorPreset12),
	}
	if err := env.cache.ReplaceMasterCategories(ctx, env.accountID, second); err != nil {
		t.Fatalf("second ReplaceMasterCategories failed: %v", err)
	}
	check("after the second replace", "id-a:Alpha Renamed:preset3|id-n:November:preset12")

	if err := env.cache.ReplaceMasterCategories(ctx, env.accountID, nil); err != nil {
		t.Fatalf("clearing ReplaceMasterCategories failed: %v", err)
	}
	check("after clearing the catalog", "")
}

func TestReplaceMasterCategoriesRefusesWhatItCannotStoreAndKeepsTheOldCatalog(t *testing.T) {
	t.Parallel()

	env := newMailTestEnv(t)
	ctx := context.Background()
	keep := []domainmail.MasterCategory{masterCategory(t, "id-keep", "Keep", domainmail.CategoryColorNone)}
	if err := env.cache.ReplaceMasterCategories(ctx, env.accountID, keep); err != nil {
		t.Fatal(err)
	}

	tooMany := make([]domainmail.MasterCategory, 0, domainmail.MaxMasterCategories+1)
	for i := 0; i <= domainmail.MaxMasterCategories; i++ {
		tooMany = append(tooMany, masterCategory(t, fmt.Sprintf("id-%d", i), fmt.Sprintf("Name %d", i), domainmail.CategoryColorNone))
	}
	for name, input := range map[string][]domainmail.MasterCategory{
		"duplicate id": {
			masterCategory(t, "id-dup", "One", domainmail.CategoryColorNone),
			masterCategory(t, "id-dup", "Two", domainmail.CategoryColorNone),
		},
		"zero value":      {{}},
		"over the bound":  tooMany,
		"valid then zero": {masterCategory(t, "id-ok", "Ok", domainmail.CategoryColorNone), {}},
	} {
		if err := env.cache.ReplaceMasterCategories(ctx, env.accountID, input); !errors.Is(err, appshared.ErrCacheInvalidData) {
			t.Errorf("%s: error = %v, want invalid cache data", name, err)
		}
	}
	got, err := env.cache.ListMasterCategories(ctx, env.accountID)
	if err != nil || describeCatalog(got) != "id-keep:Keep:none" {
		t.Fatalf("a refused replace changed the catalog to %q, %v", describeCatalog(got), err)
	}
}

func TestMasterCategoriesRejectAnotherAccount(t *testing.T) {
	t.Parallel()

	env := newMailTestEnv(t)
	ctx := context.Background()
	if _, err := env.cache.ListMasterCategories(ctx, env.otherID); !errors.Is(err, appshared.ErrCacheAccountMismatch) {
		t.Fatalf("ListMasterCategories(other) error = %v, want ErrCacheAccountMismatch", err)
	}
	err := env.cache.ReplaceMasterCategories(ctx, env.otherID, []domainmail.MasterCategory{masterCategory(t, "id", "Name", domainmail.CategoryColorNone)})
	if !errors.Is(err, appshared.ErrCacheAccountMismatch) {
		t.Fatalf("ReplaceMasterCategories(other) error = %v, want ErrCacheAccountMismatch", err)
	}
	if got, err := env.cache.ListMasterCategories(ctx, env.accountID); err != nil || len(got) != 0 {
		t.Fatalf("a refused replace stored %v, %v", got, err)
	}
}

func TestDamagedMasterCategoryRowsAreInvalidCacheData(t *testing.T) {
	t.Parallel()

	for name, damage := range map[string]string{
		"unlisted color":    `UPDATE mail_master_categories SET color = 'chartreuse'`,
		"upper color":       `UPDATE mail_master_categories SET color = 'PRESET1'`,
		"empty name":        `UPDATE mail_master_categories SET display_name = ''`,
		"control in name":   `UPDATE mail_master_categories SET display_name = 'a' || char(7) || 'b'`,
		"bidi in name":      `UPDATE mail_master_categories SET display_name = 'a' || char(8238) || 'b'`,
		"padded name":       `UPDATE mail_master_categories SET display_name = ' padded '`,
		"control in id":     `UPDATE mail_master_categories SET category_id = 'a' || char(10) || 'b'`,
		"too long name":     `UPDATE mail_master_categories SET display_name = replace(hex(zeroblob(150)), '0', 'ab')`,
		"blank category id": `UPDATE mail_master_categories SET category_id = '   '`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			env := newMailTestEnv(t)
			ctx := context.Background()
			if err := env.cache.ReplaceMasterCategories(ctx, env.accountID, []domainmail.MasterCategory{masterCategory(t, "id-1", "Synthetic", domainmail.CategoryColorPreset1)}); err != nil {
				t.Fatal(err)
			}
			db := env.accountDB.DB()
			for _, statement := range []string{`PRAGMA ignore_check_constraints = ON`, damage, `PRAGMA ignore_check_constraints = OFF`} {
				if _, err := db.ExecContext(ctx, statement); err != nil {
					t.Fatalf("damage the cache (%s): %v", statement, err)
				}
			}
			if _, err := env.cache.ListMasterCategories(ctx, env.accountID); !errors.Is(err, appshared.ErrCacheInvalidData) {
				t.Fatalf("ListMasterCategories error = %v, want invalid cache data", err)
			}
		})
	}
}

func TestMessageCategoriesRoundTripThroughTheEncryptedCache(t *testing.T) {
	t.Parallel()

	env := newMailTestEnv(t)
	ctx := context.Background()
	inbox := seedFolder(t, env, "inbox")
	cutoff := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	state, err := env.cache.EnsureFolderSyncState(ctx, inbox, cutoff)
	if err != nil {
		t.Fatalf("EnsureFolderSyncState failed: %v", err)
	}

	multi := applicationtest.MessageID("multi")
	none := applicationtest.MessageID("none")
	unknown := applicationtest.MessageID("unknown")
	state = commitPage(t, env, inbox, state, []domainmail.DeltaChange{
		upsertWithCategories(multi, cutoff.Add(3*time.Hour), optionalCategories(someCategories(t, "Work", "Zürich ☃", "a \"quoted\" <b>name</b>"))),
		upsertWithCategories(none, cutoff.Add(2*time.Hour), optionalCategories(someCategories(t))),
		upsertWithCategories(unknown, cutoff.Add(time.Hour), nil),
	}, cutoff.Add(5*time.Hour))

	want := map[domainshared.MessageID]string{
		multi:   "[Work,Zürich ☃,a \"quoted\" <b>name</b>]",
		none:    "[]",
		unknown: "unknown",
	}
	check := func(label string) {
		t.Helper()
		messages, err := env.cache.ListMessages(ctx, inbox)
		if err != nil || len(messages) != len(want) {
			t.Fatalf("%s: ListMessages = %d messages, %v", label, len(messages), err)
		}
		for _, message := range messages {
			if got := describeCategories(message.Metadata().Categories()); got != want[message.ID()] {
				t.Errorf("%s: %s categories = %s, want %s", label, message.ID().Value(), got, want[message.ID()])
			}
			read, found, err := env.cache.ReadMessage(ctx, inbox, message.ID())
			if err != nil || !found {
				t.Fatalf("%s: ReadMessage(%s) = %v, %v", label, message.ID().Value(), found, err)
			}
			if got := describeCategories(read.Message.Metadata().Categories()); got != want[message.ID()] {
				t.Errorf("%s: ReadMessage %s categories = %s, want %s", label, message.ID().Value(), got, want[message.ID()])
			}
		}
	}
	check("after commit")

	env.reopen(t)
	check("after reopening the encrypted cache")

	// A sparse update without the field keeps the cached value, a value
	// replaces it, and an explicit unknown clears it.
	state = commitPage(t, env, inbox, state, []domainmail.DeltaChange{
		upsertWithCategories(multi, cutoff.Add(3*time.Hour), nil),
		upsertWithCategories(none, cutoff.Add(2*time.Hour), optionalCategories(someCategories(t, "Home"))),
		upsertWithCategories(unknown, cutoff.Add(time.Hour), optionalCategories(someCategories(t))),
	}, cutoff.Add(6*time.Hour))
	want[none] = "[Home]"
	want[unknown] = "[]"
	check("after sparse update")

	commitPage(t, env, inbox, state, []domainmail.DeltaChange{
		upsertWithCategories(multi, cutoff.Add(3*time.Hour), optionalCategories(unknownCategories())),
	}, cutoff.Add(7*time.Hour))
	want[multi] = "unknown"
	check("after explicit unknown")
}

func TestEmptyMessageCategoriesAreStoredAsAnEmptyArrayNeverNull(t *testing.T) {
	t.Parallel()

	env := newMailTestEnv(t)
	ctx := context.Background()
	id := applicationtest.MessageID("one")
	inbox := seedFolderWithMessage(t, env, "inbox", id, false)
	db := env.accountDB.DB()
	read := func() (stored *string) {
		t.Helper()
		var text *string
		if err := db.QueryRowContext(ctx, `SELECT categories_json FROM mail_messages`).Scan(&text); err != nil {
			t.Fatal(err)
		}
		return text
	}
	if read() != nil {
		t.Fatal("a message that never had categories stored must be NULL (unknown)")
	}
	if err := env.cache.SetMessageCategories(ctx, inbox, id, nil); err != nil {
		t.Fatalf("SetMessageCategories(nil) failed: %v", err)
	}
	if got := read(); got == nil || *got != "[]" {
		t.Fatalf("categories_json = %v, want []", got)
	}
}

func TestSetMessageCategoriesStoresTheListAndClearsTheMarkerAtomically(t *testing.T) {
	t.Parallel()

	env := newMailTestEnv(t)
	ctx := context.Background()
	id := applicationtest.MessageID("one")
	inbox := seedFolderWithMessage(t, env, "inbox", id, false)
	if err := env.cache.RequireFolderWriteSync(ctx, inbox); err != nil {
		t.Fatal(err)
	}

	if err := env.cache.SetMessageCategories(ctx, inbox, id, categoryNames(t, "Work", "Home")); err != nil {
		t.Fatalf("SetMessageCategories failed: %v", err)
	}
	read := func() string {
		t.Helper()
		got, found, err := env.cache.ReadMessage(ctx, inbox, id)
		if err != nil || !found {
			t.Fatalf("ReadMessage = %v, %v", found, err)
		}
		return describeCategories(got.Message.Metadata().Categories())
	}
	if got := read(); got != "[Work,Home]" {
		t.Fatalf("stored categories = %s", got)
	}
	if required, err := env.cache.FolderWriteSyncRequired(ctx, inbox); err != nil || required {
		t.Fatalf("marker after a confirmed write = (%v, %v), want cleared", required, err)
	}
	env.reopen(t)
	if got := read(); got != "[Work,Home]" {
		t.Fatalf("categories after reopening = %s", got)
	}
}

func TestSetMessageCategoriesRefusesWhatItCannotStore(t *testing.T) {
	t.Parallel()

	env := newMailTestEnv(t)
	ctx := context.Background()
	id := applicationtest.MessageID("one")
	inbox := seedFolderWithMessage(t, env, "inbox", id, false)
	if err := env.cache.RequireFolderWriteSync(ctx, inbox); err != nil {
		t.Fatal(err)
	}

	if err := env.cache.SetMessageCategories(ctx, inbox, applicationtest.MessageID("absent"), categoryNames(t, "Work")); !errors.Is(err, appmail.ErrMessageNotCached) {
		t.Fatalf("absent message error = %v, want ErrMessageNotCached", err)
	}
	if required, _ := env.cache.FolderWriteSyncRequired(ctx, inbox); !required {
		t.Fatal("a failed write cleared the folder marker")
	}
	var many []string
	for i := 0; i <= domainmail.MaxMessageCategories; i++ {
		many = append(many, fmt.Sprintf("c%d", i))
	}
	for name, input := range map[string][]domainmail.CategoryName{
		"zero name":  {{}},
		"too many":   categoryNames(t, many...),
		"duplicates": categoryNames(t, "Work", "work"),
	} {
		if err := env.cache.SetMessageCategories(ctx, inbox, id, input); !errors.Is(err, appshared.ErrCacheInvalidData) {
			t.Errorf("%s: error = %v, want invalid cache data", name, err)
		}
	}
	foreign := applicationtest.FolderRef(applicationtest.AccountID("someone-else"), "inbox")
	if err := env.cache.SetMessageCategories(ctx, foreign, id, categoryNames(t, "Work")); err == nil {
		t.Fatal("a folder of another account was accepted")
	}
	read, _, err := env.cache.ReadMessage(ctx, inbox, id)
	if err != nil || read.Message.Metadata().Categories().IsSome() {
		t.Fatalf("a refused write changed the row: %v, %v", describeCategories(read.Message.Metadata().Categories()), err)
	}
}

func TestDamagedMessageCategoriesAreInvalidCacheData(t *testing.T) {
	t.Parallel()

	var tooMany []string
	for i := 0; i <= domainmail.MaxMessageCategories; i++ {
		tooMany = append(tooMany, fmt.Sprintf(`"c%d"`, i))
	}
	for name, stored := range map[string]string{
		"not json":        `not json`,
		"object":          `{"a":1}`,
		"json null":       `null`,
		"number item":     `["Work", 5]`,
		"null item":       `["Work", null]`,
		"empty item":      `[""]`,
		"blank item":      `["   "]`,
		"padded item":     `[" Work "]`,
		"control item":    `["a\u0007b"]`,
		"bidi item":       `["a‮b"]`,
		"duplicate items": `["Work", "work"]`,
		"too many items":  "[" + strings.Join(tooMany, ",") + "]",
		"over long item":  `["` + strings.Repeat("a", domainmail.MaxCategoryNameRunes+1) + `"]`,
		"trailing data":   `["Work"] x`,
		"empty text":      ``,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			env := newMailTestEnv(t)
			ctx := context.Background()
			id := applicationtest.MessageID("damaged")
			inbox := seedFolderWithMessage(t, env, "inbox", id, false)
			if _, err := env.accountDB.DB().ExecContext(ctx, `UPDATE mail_messages SET categories_json = ?1`, stored); err != nil {
				t.Fatalf("damage the cache: %v", err)
			}
			if _, _, err := env.cache.ReadMessage(ctx, inbox, id); !errors.Is(err, appshared.ErrCacheInvalidData) {
				t.Fatalf("ReadMessage error = %v, want invalid cache data", err)
			}
			if _, err := env.cache.ListMessages(ctx, inbox); !errors.Is(err, appshared.ErrCacheInvalidData) {
				t.Fatalf("ListMessages error = %v, want invalid cache data", err)
			}
		})
	}
}

func TestMovedAndCopiedMessagesKeepTheirCategoriesIncludingNoneAndUnknown(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		stored *categoriesOption
		want   string
	}{
		"some":    {optionalCategories(someCategories(t, "Work", "Home")), "[Work,Home]"},
		"none":    {optionalCategories(someCategories(t)), "[]"},
		"unknown": {nil, "unknown"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			env := newMailTestEnv(t)
			ctx := context.Background()
			srcID := applicationtest.MessageID("src")
			inbox := seedFolderWithMessage(t, env, "inbox", srcID, false)
			dest := applicationtest.FolderRef(env.accountID, "dest")
			cutoff := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
			state, err := env.cache.EnsureFolderSyncState(ctx, inbox, cutoff)
			if err != nil {
				t.Fatalf("EnsureFolderSyncState failed: %v", err)
			}
			commitPage(t, env, inbox, state, []domainmail.DeltaChange{
				upsertWithCategories(srcID, cutoff.Add(time.Hour), tc.stored),
			}, cutoff.Add(3*time.Hour))

			copyID := applicationtest.MessageID("copy")
			if err := env.cache.CopyCachedMessage(ctx, inbox, dest, srcID, copyID); err != nil {
				t.Fatalf("CopyCachedMessage failed: %v", err)
			}
			dstID := applicationtest.MessageID("dst")
			if err := env.cache.MoveCachedMessage(ctx, inbox, dest, srcID, dstID); err != nil {
				t.Fatalf("MoveCachedMessage failed: %v", err)
			}
			for _, id := range []domainshared.MessageID{copyID, dstID} {
				moved, found, err := env.cache.ReadMessage(ctx, dest, id)
				if err != nil || !found {
					t.Fatalf("message %s missing: %v, %v", id.Value(), found, err)
				}
				if got := describeCategories(moved.Message.Metadata().Categories()); got != tc.want {
					t.Fatalf("%s categories = %s, want %s", id.Value(), got, tc.want)
				}
			}
		})
	}
}

func TestCategoriesAreInvisibleToAnAccountsOtherCaches(t *testing.T) {
	t.Parallel()

	env := newMailTestEnv(t)
	ctx := context.Background()
	if err := env.cache.ReplaceMasterCategories(ctx, env.accountID, []domainmail.MasterCategory{masterCategory(t, "id", "Mine", domainmail.CategoryColorNone)}); err != nil {
		t.Fatal(err)
	}
	// A row another account id left in the same file never reaches this account.
	if _, err := env.accountDB.DB().ExecContext(ctx, `
		INSERT INTO mail_master_categories (account_id, category_id, display_name, color, sort_order)
		VALUES ('someone-else', 'id-2', 'Theirs', 'none', 0)`); err != nil {
		t.Fatal(err)
	}
	got, err := env.cache.ListMasterCategories(ctx, env.accountID)
	if err != nil || describeCatalog(got) != "id:Mine:none" {
		t.Fatalf("catalog = %q, %v; want only this account's entries", describeCatalog(got), err)
	}
	if err := env.cache.ReplaceMasterCategories(ctx, env.accountID, nil); err != nil {
		t.Fatal(err)
	}
	var theirs int
	if err := env.accountDB.DB().QueryRowContext(ctx, `SELECT count(*) FROM mail_master_categories WHERE account_id = 'someone-else'`).Scan(&theirs); err != nil || theirs != 1 {
		t.Fatalf("replacing this account's catalog touched another account's rows: %d, %v", theirs, err)
	}
}

func TestCategoryNamesAreEncryptedOnDisk(t *testing.T) {
	t.Parallel()

	env := newMailTestEnv(t)
	ctx := context.Background()
	const catalogMarker = "SYNTHETIC_CATALOG_MARKER_5d1f90aa"
	const messageMarker = "SYNTHETIC_MESSAGE_CATEGORY_MARKER_c3b77e21"
	id := applicationtest.MessageID("one")
	inbox := seedFolderWithMessage(t, env, "inbox", id, false)
	if err := env.cache.ReplaceMasterCategories(ctx, env.accountID, []domainmail.MasterCategory{masterCategory(t, "id-1", catalogMarker, domainmail.CategoryColorPreset2)}); err != nil {
		t.Fatal(err)
	}
	if err := env.cache.SetMessageCategories(ctx, inbox, id, categoryNames(t, messageMarker)); err != nil {
		t.Fatal(err)
	}

	paths := env.accountDB.Paths()
	if err := env.accountDB.Close(); err != nil {
		t.Fatalf("Close() failed: %v", err)
	}
	for _, file := range []string{paths.DatabasePath, paths.DatabasePath + "-wal", paths.DatabasePath + "-shm"} {
		raw, err := os.ReadFile(file)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			t.Fatalf("ReadFile(%s) failed: %v", file, err)
		}
		for _, marker := range []string{catalogMarker, messageMarker} {
			if bytes.Contains(raw, []byte(marker)) {
				t.Fatalf("%s leaked a category name in plaintext", file)
			}
		}
	}
}
