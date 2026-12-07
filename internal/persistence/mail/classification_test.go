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
)

type classificationOption = domainshared.Option[domainmail.InferenceClassification]

func classificationOf(c domainmail.InferenceClassification) classificationOption {
	return domainshared.Some(c)
}

func classificationUnknown() classificationOption {
	return domainshared.None[domainmail.InferenceClassification]()
}

// upsertWithClassification builds a complete upsert whose classification is
// set to value, or left unset when value is nil.
func upsertWithClassification(id domainshared.MessageID, received time.Time, value *classificationOption) domainmail.DeltaChange {
	change := makeUpsert(id, "Synthetic subject", received, domainmail.ReadStateUnread, "")
	patch, _ := change.Upsert()
	if value != nil {
		patch.SetInferenceClassification(*value)
	}
	return domainmail.NewUpsertChange(id, patch)
}

func optionalClassification(value classificationOption) *classificationOption { return &value }

func TestInferenceClassificationRoundTripsThroughTheEncryptedCache(t *testing.T) {
	t.Parallel()

	env := newMailTestEnv(t)
	ctx := context.Background()
	inbox := seedFolder(t, env, "inbox")
	cutoff := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	state, err := env.cache.EnsureFolderSyncState(ctx, inbox, cutoff)
	if err != nil {
		t.Fatalf("EnsureFolderSyncState failed: %v", err)
	}

	focusedID := applicationtest.MessageID("focused")
	otherID := applicationtest.MessageID("other")
	unknownID := applicationtest.MessageID("unknown")
	state = commitPage(t, env, inbox, state, []domainmail.DeltaChange{
		upsertWithClassification(focusedID, cutoff.Add(3*time.Hour), optionalClassification(classificationOf(domainmail.InferenceClassificationFocused))),
		upsertWithClassification(otherID, cutoff.Add(2*time.Hour), optionalClassification(classificationOf(domainmail.InferenceClassificationOther))),
		upsertWithClassification(unknownID, cutoff.Add(time.Hour), nil),
	}, cutoff.Add(5*time.Hour))

	want := map[domainshared.MessageID]classificationOption{
		focusedID: classificationOf(domainmail.InferenceClassificationFocused),
		otherID:   classificationOf(domainmail.InferenceClassificationOther),
		unknownID: classificationUnknown(),
	}
	check := func(label string) {
		t.Helper()
		messages, err := env.cache.ListMessages(ctx, inbox)
		if err != nil || len(messages) != len(want) {
			t.Fatalf("%s: ListMessages = %d messages, %v", label, len(messages), err)
		}
		for _, message := range messages {
			if got := message.Metadata().InferenceClassification(); got != want[message.ID()] {
				t.Errorf("%s: %s classification = %v, want %v", label, message.ID().Value(), got, want[message.ID()])
			}
			read, found, err := env.cache.ReadMessage(ctx, inbox, message.ID())
			if err != nil || !found {
				t.Fatalf("%s: ReadMessage(%s) = %v, %v", label, message.ID().Value(), found, err)
			}
			if got := read.Message.Metadata().InferenceClassification(); got != want[message.ID()] {
				t.Errorf("%s: ReadMessage %s classification = %v, want %v", label, message.ID().Value(), got, want[message.ID()])
			}
		}
	}
	check("after commit")

	env.reopen(t)
	check("after reopening the encrypted cache")

	// A sparse update without the field keeps the cached value, a value
	// replaces it, and an explicit unknown clears it.
	state = commitPage(t, env, inbox, state, []domainmail.DeltaChange{
		upsertWithClassification(focusedID, cutoff.Add(3*time.Hour), nil),
		upsertWithClassification(otherID, cutoff.Add(2*time.Hour), optionalClassification(classificationOf(domainmail.InferenceClassificationFocused))),
		upsertWithClassification(unknownID, cutoff.Add(time.Hour), optionalClassification(classificationOf(domainmail.InferenceClassificationOther))),
	}, cutoff.Add(6*time.Hour))
	want[otherID] = classificationOf(domainmail.InferenceClassificationFocused)
	want[unknownID] = classificationOf(domainmail.InferenceClassificationOther)
	check("after sparse update")

	commitPage(t, env, inbox, state, []domainmail.DeltaChange{
		upsertWithClassification(focusedID, cutoff.Add(3*time.Hour), optionalClassification(classificationUnknown())),
	}, cutoff.Add(7*time.Hour))
	want[focusedID] = classificationUnknown()
	check("after explicit unknown")
}

func TestMovedAndCopiedMessagesKeepTheirClassificationIncludingUnknown(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		stored *classificationOption
		want   classificationOption
	}{
		"other":   {optionalClassification(classificationOf(domainmail.InferenceClassificationOther)), classificationOf(domainmail.InferenceClassificationOther)},
		"unknown": {nil, classificationUnknown()},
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
				upsertWithClassification(srcID, cutoff.Add(time.Hour), tc.stored),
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
				if got := moved.Message.Metadata().InferenceClassification(); got != tc.want {
					t.Fatalf("%s classification = %v, want %v", id.Value(), got, tc.want)
				}
			}
		})
	}
}

func TestDamagedInferenceClassificationColumnIsInvalidCacheData(t *testing.T) {
	t.Parallel()

	env := newMailTestEnv(t)
	ctx := context.Background()
	id := applicationtest.MessageID("damaged")
	inbox := seedFolderWithMessage(t, env, "inbox", id, false)
	db := env.accountDB.DB()
	for _, statement := range []string{
		`PRAGMA ignore_check_constraints = ON`,
		`UPDATE mail_messages SET inference_classification = 'primary'`,
		`PRAGMA ignore_check_constraints = OFF`,
	} {
		if _, err := db.ExecContext(ctx, statement); err != nil {
			t.Fatalf("damage the cache (%s): %v", statement, err)
		}
	}
	if _, _, err := env.cache.ReadMessage(ctx, inbox, id); !errors.Is(err, appshared.ErrCacheInvalidData) {
		t.Fatalf("ReadMessage error = %v, want invalid cache data", err)
	}
	if _, err := env.cache.ListMessages(ctx, inbox); !errors.Is(err, appshared.ErrCacheInvalidData) {
		t.Fatalf("ListMessages error = %v, want invalid cache data", err)
	}
}

func TestSetMessageInferenceClassificationStoresTheValueAndClearsTheMarkerAtomically(t *testing.T) {
	t.Parallel()

	env := newMailTestEnv(t)
	ctx := context.Background()
	id := applicationtest.MessageID("one")
	inbox := seedFolderWithMessage(t, env, "inbox", id, false)
	if err := env.cache.RequireFolderWriteSync(ctx, inbox); err != nil {
		t.Fatal(err)
	}

	if err := env.cache.SetMessageInferenceClassification(ctx, inbox, id, domainmail.InferenceClassificationOther); err != nil {
		t.Fatalf("SetMessageInferenceClassification failed: %v", err)
	}
	read, found, err := env.cache.ReadMessage(ctx, inbox, id)
	if err != nil || !found {
		t.Fatalf("ReadMessage = %v, %v", found, err)
	}
	if got, ok := read.Message.Metadata().InferenceClassification().Get(); !ok || got != domainmail.InferenceClassificationOther {
		t.Fatalf("stored classification = (%v, %v), want Other", got, ok)
	}
	if required, err := env.cache.FolderWriteSyncRequired(ctx, inbox); err != nil || required {
		t.Fatalf("marker after a confirmed write = (%v, %v), want cleared", required, err)
	}

	env.reopen(t)
	read, _, err = env.cache.ReadMessage(ctx, inbox, id)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := read.Message.Metadata().InferenceClassification().Get(); !ok || got != domainmail.InferenceClassificationOther {
		t.Fatalf("classification after reopening = (%v, %v), want Other", got, ok)
	}
}

func TestSetMessageInferenceClassificationRefusesWhatItCannotStore(t *testing.T) {
	t.Parallel()

	env := newMailTestEnv(t)
	ctx := context.Background()
	id := applicationtest.MessageID("one")
	inbox := seedFolderWithMessage(t, env, "inbox", id, false)
	if err := env.cache.RequireFolderWriteSync(ctx, inbox); err != nil {
		t.Fatal(err)
	}

	if err := env.cache.SetMessageInferenceClassification(ctx, inbox, applicationtest.MessageID("absent"), domainmail.InferenceClassificationOther); !errors.Is(err, appmail.ErrMessageNotCached) {
		t.Fatalf("absent message error = %v, want ErrMessageNotCached", err)
	}
	if required, _ := env.cache.FolderWriteSyncRequired(ctx, inbox); !required {
		t.Fatal("a failed write cleared the folder marker")
	}
	for _, bad := range []domainmail.InferenceClassification{0, 3} {
		if err := env.cache.SetMessageInferenceClassification(ctx, inbox, id, bad); !errors.Is(err, appshared.ErrCacheInvalidData) {
			t.Fatalf("classification %d error = %v, want invalid cache data", bad, err)
		}
	}
	foreign := applicationtest.FolderRef(applicationtest.AccountID("someone-else"), "inbox")
	if err := env.cache.SetMessageInferenceClassification(ctx, foreign, id, domainmail.InferenceClassificationOther); err == nil {
		t.Fatal("a folder of another account was accepted")
	}
	read, _, err := env.cache.ReadMessage(ctx, inbox, id)
	if err != nil || read.Message.Metadata().InferenceClassification().IsSome() {
		t.Fatalf("a refused write changed the row: %v, %v", read.Message.Metadata().InferenceClassification(), err)
	}
}
