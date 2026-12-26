package mail_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"testing"

	"einfach-mail/internal/application/applicationtest"
	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

func syntheticRecovery(t *testing.T, mutate func(*domainmail.ComposerRecoveryInput)) domainmail.ComposerRecovery {
	t.Helper()
	input := domainmail.ComposerRecoveryInput{
		Kind:    domainmail.RecoveryNewMessage,
		To:      "ada@example.test",
		Cc:      "bo@example.test; not an address yet",
		Subject: "Synthetic subject",
		Body:    `{"paragraphs":[{"runs":[{"text":"Hello"}]}]}`,
		From:    "alias@example.test",
		Files:   []string{"/tmp/synthetic/report.txt"},
	}
	if mutate != nil {
		mutate(&input)
	}
	return applicationtest.Must(domainmail.NewComposerRecovery(input))
}

func TestComposerRecoveryRoundTripOverwriteAndClear(t *testing.T) {
	t.Parallel()

	env := newMailTestEnv(t)
	ctx := context.Background()

	if _, found, err := env.cache.LoadComposerRecovery(ctx, env.accountID); err != nil || found {
		t.Fatalf("LoadComposerRecovery() on a fresh cache = (found %v, %v), want none", found, err)
	}
	first := syntheticRecovery(t, func(i *domainmail.ComposerRecoveryInput) { i.PlainOnly = true })
	if err := env.cache.SaveComposerRecovery(ctx, env.accountID, first); err != nil {
		t.Fatalf("SaveComposerRecovery() failed: %v", err)
	}
	got, found, err := env.cache.LoadComposerRecovery(ctx, env.accountID)
	if err != nil || !found {
		t.Fatalf("LoadComposerRecovery() = (found %v, %v), want the saved snapshot", found, err)
	}
	if want, have := first.Input(), got.Input(); have.To != want.To || have.Cc != want.Cc || have.Subject != want.Subject ||
		have.Body != want.Body || have.From != want.From || !have.PlainOnly || len(have.Files) != 1 || have.Files[0] != want.Files[0] {
		t.Fatalf("snapshot after a round trip = %+v, want %+v", have, want)
	}

	source := domainmail.NewReplySource(
		domainmail.NewFolderReference(env.accountID, applicationtest.Must(domainshared.NewFolderID("inbox"))),
		applicationtest.Must(domainshared.NewMessageID("message-1")),
	)
	second := syntheticRecovery(t, func(i *domainmail.ComposerRecoveryInput) {
		i.Kind, i.Source, i.Files, i.From = domainmail.RecoveryReplyAll, domainshared.Some(source), nil, ""
		i.SourceSubject = domainshared.Some("Synthetic original")
	})
	if err := env.cache.SaveComposerRecovery(ctx, env.accountID, second); err != nil {
		t.Fatalf("SaveComposerRecovery(overwrite) failed: %v", err)
	}
	got, _, err = env.cache.LoadComposerRecovery(ctx, env.accountID)
	if err != nil {
		t.Fatalf("LoadComposerRecovery() after overwrite failed: %v", err)
	}
	have := got.Input()
	haveSource, hasSource := have.Source.Get()
	if have.Kind != domainmail.RecoveryReplyAll || !hasSource || haveSource.MessageID().Value() != "message-1" ||
		haveSource.Folder().FolderID().Value() != "inbox" || have.SourceSubject != domainshared.Some("Synthetic original") || haveSource.AccountID() != env.accountID || have.PlainOnly || len(have.Files) != 0 {
		t.Fatalf("snapshot after overwrite = %+v, want the reply all with its source and no files", have)
	}

	if err := env.cache.ClearComposerRecovery(ctx, env.accountID); err != nil {
		t.Fatalf("ClearComposerRecovery() failed: %v", err)
	}
	if err := env.cache.ClearComposerRecovery(ctx, env.accountID); err != nil {
		t.Fatalf("ClearComposerRecovery() with nothing kept failed: %v", err)
	}
	if _, found, err := env.cache.LoadComposerRecovery(ctx, env.accountID); err != nil || found {
		t.Fatalf("LoadComposerRecovery() after clearing = (found %v, %v), want none", found, err)
	}
}

func TestComposerRecoverySurvivesReopenAndIsEncryptedOnDisk(t *testing.T) {
	t.Parallel()

	env := newMailTestEnv(t)
	ctx := context.Background()
	const marker = "SYNTHETIC_RECOVERY_MARKER_5c1d9e"

	snapshot := syntheticRecovery(t, func(i *domainmail.ComposerRecoveryInput) {
		i.Subject, i.Files = marker, []string{"/tmp/" + marker + ".txt"}
	})
	if err := env.cache.SaveComposerRecovery(ctx, env.accountID, snapshot); err != nil {
		t.Fatalf("SaveComposerRecovery() failed: %v", err)
	}
	cache := env.reopen(t)
	got, found, err := cache.LoadComposerRecovery(ctx, env.accountID)
	if err != nil || !found || got.Input().Subject != marker {
		t.Fatalf("LoadComposerRecovery() after reopen = (found %v, %v), want the saved snapshot", found, err)
	}

	paths := env.accountDB.Paths()
	if err := env.accountDB.Close(); err != nil {
		t.Fatalf("Close() failed: %v", err)
	}
	for _, file := range []string{paths.DatabasePath, paths.DatabasePath + "-wal"} {
		raw, err := os.ReadFile(file)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			t.Fatalf("ReadFile(%s) failed: %v", file, err)
		}
		if bytes.Contains(raw, []byte(marker)) {
			t.Fatalf("%s leaked the snapshot in plaintext", file)
		}
	}
}

func TestComposerRecoveryRejectsAnotherAccount(t *testing.T) {
	t.Parallel()

	env := newMailTestEnv(t)
	ctx := context.Background()

	if _, _, err := env.cache.LoadComposerRecovery(ctx, env.otherID); !errors.Is(err, appshared.ErrCacheAccountMismatch) {
		t.Fatalf("LoadComposerRecovery(other) error = %v, want ErrCacheAccountMismatch", err)
	}
	if err := env.cache.SaveComposerRecovery(ctx, env.otherID, syntheticRecovery(t, nil)); !errors.Is(err, appshared.ErrCacheAccountMismatch) {
		t.Fatalf("SaveComposerRecovery(other) error = %v, want ErrCacheAccountMismatch", err)
	}
	if err := env.cache.ClearComposerRecovery(ctx, env.otherID); !errors.Is(err, appshared.ErrCacheAccountMismatch) {
		t.Fatalf("ClearComposerRecovery(other) error = %v, want ErrCacheAccountMismatch", err)
	}
	otherSource := domainmail.NewReplySource(
		domainmail.NewFolderReference(env.otherID, applicationtest.Must(domainshared.NewFolderID("inbox"))),
		applicationtest.Must(domainshared.NewMessageID("message-1")),
	)
	foreign := syntheticRecovery(t, func(i *domainmail.ComposerRecoveryInput) {
		i.Kind, i.Source = domainmail.RecoveryReply, domainshared.Some(otherSource)
	})
	if err := env.cache.SaveComposerRecovery(ctx, env.accountID, foreign); !errors.Is(err, appshared.ErrCacheAccountMismatch) {
		t.Fatalf("SaveComposerRecovery(source of another account) error = %v, want ErrCacheAccountMismatch", err)
	}
}

func TestComposerRecoveryDamagedRowIsInvalidData(t *testing.T) {
	t.Parallel()

	env := newMailTestEnv(t)
	ctx := context.Background()
	for name, files := range map[string]string{
		"not JSON":          `not json`,
		"relative path":     `["report.txt"]`,
		"too many files":    `["/a","/a","/a","/a","/a","/a","/a","/a","/a","/a","/a","/a","/a","/a","/a","/a","/a","/a","/a","/a","/a"]`,
		"a path with a NUL": `["/tmp/a\u0000b"]`,
	} {
		if _, err := env.accountDB.DB().ExecContext(ctx, `DELETE FROM mail_composer_recovery`); err != nil {
			t.Fatalf("%s: clear failed: %v", name, err)
		}
		if _, err := env.accountDB.DB().ExecContext(ctx, `
			INSERT INTO mail_composer_recovery (
				account_id, kind, source_folder_id, source_message_id, to_text, cc_text, bcc_text,
				subject, body, plain_only, from_address, files_json
			) VALUES (?1, 'new_message', NULL, NULL, '', '', '', '', '{}', 0, '', ?2)`,
			env.accountID.Value(), files); err != nil {
			t.Fatalf("%s: insert failed: %v", name, err)
		}
		if _, found, err := env.cache.LoadComposerRecovery(ctx, env.accountID); !errors.Is(err, appshared.ErrCacheInvalidData) || found {
			t.Errorf("%s: LoadComposerRecovery() = (found %v, %v), want ErrCacheInvalidData", name, found, err)
		}
	}
}
