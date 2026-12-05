package mail_test

import (
	"context"
	"testing"
	"time"

	"einfach-mail/internal/application/applicationtest"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

type importanceOption = domainshared.Option[domainmail.Importance]

func importanceLevel(level domainmail.Importance) importanceOption { return domainshared.Some(level) }

func importanceUnknown() importanceOption { return domainshared.None[domainmail.Importance]() }

// upsertWithImportance builds a complete upsert whose importance is set to
// level, or left unset when level is nil.
func upsertWithImportance(id domainshared.MessageID, received time.Time, level *importanceOption) domainmail.DeltaChange {
	change := makeUpsert(id, "Synthetic subject", received, domainmail.ReadStateUnread, "")
	patch, _ := change.Upsert()
	if level != nil {
		patch.SetImportance(*level)
	}
	return domainmail.NewUpsertChange(id, patch)
}

func optionalImportance(value importanceOption) *importanceOption { return &value }

func TestImportanceRoundTripsThroughTheEncryptedCache(t *testing.T) {
	t.Parallel()

	env := newMailTestEnv(t)
	ctx := context.Background()
	inbox := seedFolder(t, env, "inbox")
	cutoff := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	state, err := env.cache.EnsureFolderSyncState(ctx, inbox, cutoff)
	if err != nil {
		t.Fatalf("EnsureFolderSyncState failed: %v", err)
	}

	highID := applicationtest.MessageID("high")
	normalID := applicationtest.MessageID("normal")
	lowID := applicationtest.MessageID("low")
	unknownID := applicationtest.MessageID("unknown")
	state = commitPage(t, env, inbox, state, []domainmail.DeltaChange{
		upsertWithImportance(highID, cutoff.Add(4*time.Hour), optionalImportance(importanceLevel(domainmail.ImportanceHigh))),
		upsertWithImportance(normalID, cutoff.Add(3*time.Hour), optionalImportance(importanceLevel(domainmail.ImportanceNormal))),
		upsertWithImportance(lowID, cutoff.Add(2*time.Hour), optionalImportance(importanceLevel(domainmail.ImportanceLow))),
		upsertWithImportance(unknownID, cutoff.Add(time.Hour), nil),
	}, cutoff.Add(5*time.Hour))

	want := map[domainshared.MessageID]importanceOption{
		highID:    importanceLevel(domainmail.ImportanceHigh),
		normalID:  importanceLevel(domainmail.ImportanceNormal),
		lowID:     importanceLevel(domainmail.ImportanceLow),
		unknownID: importanceUnknown(),
	}
	check := func(label string) {
		t.Helper()
		messages, err := env.cache.ListMessages(ctx, inbox)
		if err != nil || len(messages) != len(want) {
			t.Fatalf("%s: ListMessages = %d messages, %v", label, len(messages), err)
		}
		for _, message := range messages {
			if got := message.Metadata().Importance(); got != want[message.ID()] {
				t.Errorf("%s: %s importance = %v, want %v", label, message.ID().Value(), got, want[message.ID()])
			}
			read, found, err := env.cache.ReadMessage(ctx, inbox, message.ID())
			if err != nil || !found {
				t.Fatalf("%s: ReadMessage(%s) = %v, %v", label, message.ID().Value(), found, err)
			}
			if got := read.Message.Metadata().Importance(); got != want[message.ID()] {
				t.Errorf("%s: ReadMessage %s importance = %v, want %v", label, message.ID().Value(), got, want[message.ID()])
			}
		}
	}
	check("after commit")

	env.reopen(t)
	check("after reopening the encrypted cache")

	// A sparse update without the field keeps the cached value, a value
	// replaces it, and an explicit unknown clears it.
	state = commitPage(t, env, inbox, state, []domainmail.DeltaChange{
		upsertWithImportance(highID, cutoff.Add(4*time.Hour), nil),
		upsertWithImportance(normalID, cutoff.Add(3*time.Hour), optionalImportance(importanceLevel(domainmail.ImportanceHigh))),
		upsertWithImportance(unknownID, cutoff.Add(time.Hour), optionalImportance(importanceLevel(domainmail.ImportanceLow))),
	}, cutoff.Add(6*time.Hour))
	want[normalID] = importanceLevel(domainmail.ImportanceHigh)
	want[unknownID] = importanceLevel(domainmail.ImportanceLow)
	check("after sparse update")

	commitPage(t, env, inbox, state, []domainmail.DeltaChange{
		upsertWithImportance(highID, cutoff.Add(4*time.Hour), optionalImportance(importanceUnknown())),
	}, cutoff.Add(7*time.Hour))
	want[highID] = importanceUnknown()
	check("after explicit unknown")
}

func TestMovedMessageKeepsItsImportance(t *testing.T) {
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
		upsertWithImportance(srcID, cutoff.Add(time.Hour), optionalImportance(importanceLevel(domainmail.ImportanceHigh))),
	}, cutoff.Add(3*time.Hour))

	dstID := applicationtest.MessageID("dst")
	if err := env.cache.MoveCachedMessage(ctx, inbox, dest, srcID, dstID); err != nil {
		t.Fatalf("MoveCachedMessage failed: %v", err)
	}
	moved, found, err := env.cache.ReadMessage(ctx, dest, dstID)
	if err != nil || !found {
		t.Fatalf("moved message missing: %v, %v", found, err)
	}
	if got, ok := moved.Message.Metadata().Importance().Get(); !ok || got != domainmail.ImportanceHigh {
		t.Fatalf("moved importance = (%v, %v), want (High, true)", got, ok)
	}
}

func TestDamagedImportanceColumnIsInvalidCacheData(t *testing.T) {
	t.Parallel()

	env := newMailTestEnv(t)
	ctx := context.Background()
	id := applicationtest.MessageID("damaged")
	inbox := seedFolderWithMessage(t, env, "inbox", id, false)
	// The CHECK constraint refuses a bad value, so rebuild the column without it
	// the way a damaged or foreign cache could hold one.
	db := env.accountDB.DB()
	for _, statement := range []string{
		`PRAGMA ignore_check_constraints = ON`,
		`UPDATE mail_messages SET importance = 'urgent'`,
		`PRAGMA ignore_check_constraints = OFF`,
	} {
		if _, err := db.ExecContext(ctx, statement); err != nil {
			t.Fatalf("damage the cache (%s): %v", statement, err)
		}
	}
	if _, _, err := env.cache.ReadMessage(ctx, inbox, id); err == nil {
		t.Fatal("ReadMessage accepted an unknown importance, want an invalid cache data error")
	}
}
