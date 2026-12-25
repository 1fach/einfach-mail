package mail_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	"einfach-mail/internal/application/applicationtest"
	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

func TestMailWritesRequireAccountSync(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t)
	f.cache.SeedFolders(f.provider.Folders...)
	f.cache.SeedMessage(applicationtest.Message(f.inbox, f.message, domainmail.ReadStateUnread), domainshared.None[domainmail.MessageBody]())

	_, err := f.workflow.SetMessageReadState(context.Background(), f.inbox, f.message, domainmail.ReadStateRead)
	if !errors.Is(err, appmail.ErrAccountSyncRequired) {
		t.Fatalf("SetMessageReadState() error = %v, want ErrAccountSyncRequired", err)
	}
	if f.writes() != 0 || f.cache.WriteMarker(f.inbox) {
		t.Fatal("write dispatched or marked before the account synced")
	}
}

func TestUnsupportedActionsDispatchNothing(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	actions := map[string]func(f *mailFixture) error{
		"read state": func(f *mailFixture) error {
			_, err := f.workflow.SetMessageReadState(ctx, f.inbox, f.message, domainmail.ReadStateRead)
			return err
		},
		"follow-up flag": func(f *mailFixture) error {
			_, err := f.workflow.SetMessageFollowUpFlagStatus(ctx, f.inbox, f.message, domainmail.FollowUpComplete)
			return err
		},
		"mark folder read": func(f *mailFixture) error {
			_, err := f.workflow.MarkFolderRead(ctx, f.inbox)
			return err
		},
		"move": func(f *mailFixture) error {
			_, err := f.workflow.MoveMessage(ctx, f.inbox, f.message, f.custom)
			return err
		},
		"copy": func(f *mailFixture) error {
			_, err := f.workflow.CopyMessage(ctx, f.inbox, f.message, f.custom)
			return err
		},
		"archive": func(f *mailFixture) error {
			_, err := f.workflow.MoveMessageToWellKnownFolder(ctx, f.inbox, f.message, domainmail.FolderKindArchive)
			return err
		},
		"delete": func(f *mailFixture) error {
			_, err := f.workflow.MoveMessageToWellKnownFolder(ctx, f.inbox, f.message, domainmail.FolderKindDeletedItems)
			return err
		},
		"junk": func(f *mailFixture) error {
			_, err := f.workflow.SetJunkStatus(ctx, f.inbox, f.message, domainmail.JunkStatusJunk)
			return err
		},
		"send": func(f *mailFixture) error {
			_, err := f.workflow.SendMessage(ctx, syntheticDraft(t), syncStart)
			return err
		},
		"create folder": func(f *mailFixture) error {
			_, err := f.workflow.CreateFolder(ctx, appmail.FolderCreateRequest{DisplayName: folderName(t)})
			return err
		},
		"rename folder": func(f *mailFixture) error {
			_, err := f.workflow.RenameFolder(ctx, appmail.FolderRenameRequest{Folder: f.custom, DisplayName: folderName(t)})
			return err
		},
		"move folder": func(f *mailFixture) error {
			_, err := f.workflow.MoveFolder(ctx, appmail.FolderMoveRequest{Folder: f.child, Destination: f.archive})
			return err
		},
	}
	for name, action := range actions {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newMailFixture(t).synced(t)
			f.provider.Capabilities = domainaccount.NewMailCapabilities()
			if err := action(f); !errors.Is(err, appshared.ErrUnsupportedOperation) {
				t.Fatalf("error = %v, want ErrUnsupportedOperation", err)
			}
			if f.writes() != 0 {
				t.Fatal("unsupported action reached the provider")
			}
			if f.cache.WriteMarker(f.inbox) || f.cache.Count("StagePendingSend") != 0 {
				t.Fatal("unsupported action left a recovery marker")
			}
			if !f.recovery.MailSyncReady() {
				t.Fatal("unsupported action blocked mail writes")
			}
		})
	}
}

func TestSetMessageReadStateMarkerRules(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		provider   func(domainmail.ReadState) (domainmail.ReadState, error)
		wantErr    error
		wantMarker bool
		wantState  domainmail.ReadState
	}{
		{"confirmed", nil, nil, false, domainmail.ReadStateRead},
		{"rejected", func(domainmail.ReadState) (domainmail.ReadState, error) {
			return 0, appshared.ErrAccessDenied
		}, appshared.ErrAccessDenied, false, domainmail.ReadStateUnread},
		{"outcome unknown", func(domainmail.ReadState) (domainmail.ReadState, error) {
			return 0, appmail.ErrMessageUpdateOutcomeUnknown
		}, appmail.ErrMessageUpdateOutcomeUnknown, true, domainmail.ReadStateUnread},
		{"cancelled", func(domainmail.ReadState) (domainmail.ReadState, error) {
			return 0, context.Canceled
		}, context.Canceled, true, domainmail.ReadStateUnread},
		{"wrong confirmation", func(domainmail.ReadState) (domainmail.ReadState, error) {
			return domainmail.ReadStateUnread, nil
		}, appmail.ErrMessageUpdateOutcomeUnknown, true, domainmail.ReadStateUnread},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			f := newMailFixture(t).synced(t)
			f.provider.SetReadStateFn = test.provider
			markedAtDispatch := false
			f.provider.OnWrite = func(string) { markedAtDispatch = f.cache.WriteMarker(f.inbox) }

			outcome, err := f.workflow.SetMessageReadState(context.Background(), f.inbox, f.message, domainmail.ReadStateRead)
			if !errors.Is(err, test.wantErr) || (test.wantErr == nil) != (err == nil) {
				t.Fatalf("SetMessageReadState() error = %v, want %v", err, test.wantErr)
			}
			if err == nil && (outcome.State != domainmail.ReadStateRead || outcome.CacheErr != nil) {
				t.Fatalf("outcome = %+v", outcome)
			}
			if !markedAtDispatch {
				t.Fatal("folder marker was not committed before dispatch")
			}
			if got := f.cache.WriteMarker(f.inbox); got != test.wantMarker {
				t.Fatalf("folder marker = %t, want %t", got, test.wantMarker)
			}
			if got := f.cached(t, f.inbox, f.message).Metadata().ReadState(); got != test.wantState {
				t.Fatalf("cached read state = %v, want %v", got, test.wantState)
			}
			if !test.wantMarker {
				return
			}
			_, err = f.workflow.SetMessageReadState(context.Background(), f.inbox, f.message, domainmail.ReadStateRead)
			if !errors.Is(err, appmail.ErrFolderSyncRequired) || f.writes() != 1 {
				t.Fatalf("retry error = %v after %d writes; an uncertain write must never be retried", err, f.writes())
			}
		})
	}
}

func TestSetMessageReadStateUncachedMessage(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	_, err := f.workflow.SetMessageReadState(context.Background(), f.inbox, applicationtest.MessageID("missing"), domainmail.ReadStateRead)
	if !errors.Is(err, appmail.ErrMessageNotCached) || f.writes() != 0 || f.cache.WriteMarker(f.inbox) {
		t.Fatalf("error = %v, writes %d", err, f.writes())
	}
}

func TestSetMessageFollowUpFlagComplete(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	outcome, err := f.workflow.SetMessageFollowUpFlagStatus(context.Background(), f.inbox, f.message, domainmail.FollowUpComplete)
	if err != nil || outcome.Status != domainmail.FollowUpComplete || outcome.CacheErr != nil {
		t.Fatalf("SetMessageFollowUpFlagStatus() = %+v, %v", outcome, err)
	}
	status, _ := f.cached(t, f.inbox, f.message).Metadata().FollowUpFlagStatus().Get()
	if status != domainmail.FollowUpComplete {
		t.Fatalf("cached flag = %v, want Complete", status)
	}
	if f.cache.WriteMarker(f.inbox) {
		t.Fatal("confirmed flag update kept the marker")
	}
}

func TestMarkFolderReadReconciliation(t *testing.T) {
	t.Parallel()
	allFailed, err := appmail.NewMarkFolderReadCounts(2, appmail.MarkFolderReadBreakdown{Failed: 2})
	if err != nil {
		t.Fatal(err)
	}
	someConfirmed, err := appmail.NewMarkFolderReadCounts(2, appmail.MarkFolderReadBreakdown{Confirmed: 1, Failed: 1})
	if err != nil {
		t.Fatal(err)
	}
	allUncertain, err := appmail.NewMarkFolderReadCounts(41, appmail.MarkFolderReadBreakdown{Uncertain: 20, NotAttempted: 21})
	if err != nil {
		t.Fatal(err)
	}
	throttled, err := appmail.NewMarkFolderReadCounts(41, appmail.MarkFolderReadBreakdown{Confirmed: 18, Failed: 2, NotAttempted: 21})
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name       string
		report     appmail.MarkFolderReadReport
		err        error
		want       appmail.MarkFolderReadReconciliation
		wantMarker bool
	}{
		{"no unread", appmail.NoUnreadReport(), nil, appmail.MarkFolderReadNotRequired, false},
		{"folder level", appmail.FolderLevelReport(appmail.MarkFolderReadConfirmed), nil, appmail.MarkFolderReadFolderDeltaRequired, true},
		{"items all failed", appmail.ItemsReport(allFailed), nil, appmail.MarkFolderReadNotRequired, false},
		{"items partly confirmed", appmail.ItemsReport(someConfirmed), nil, appmail.MarkFolderReadFolderDeltaRequired, true},
		{"items all uncertain keep the marker", appmail.ItemsReport(allUncertain), nil, appmail.MarkFolderReadFolderDeltaRequired, true},
		{"items throttled mid-run keep the marker", appmail.ItemsReport(throttled), nil, appmail.MarkFolderReadFolderDeltaRequired, true},
		{"outcome unknown", appmail.MarkFolderReadReport{}, appmail.ErrMessageUpdateOutcomeUnknown, 0, true},
		{"read receipt risk", appmail.MarkFolderReadReport{}, appmail.ErrReadReceiptRisk, 0, false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			f := newMailFixture(t).synced(t)
			f.provider.MarkFolderFn = func() (appmail.MarkFolderReadReport, error) { return test.report, test.err }
			outcome, err := f.workflow.MarkFolderRead(context.Background(), f.inbox)
			if !errors.Is(err, test.err) || (test.err == nil) != (err == nil) {
				t.Fatalf("MarkFolderRead() error = %v, want %v", err, test.err)
			}
			if err == nil && outcome.Reconciliation != test.want {
				t.Fatalf("Reconciliation = %v, want %v", outcome.Reconciliation, test.want)
			}
			if got := f.cache.WriteMarker(f.inbox); got != test.wantMarker {
				t.Fatalf("folder marker = %t, want %t", got, test.wantMarker)
			}
			if got := f.cached(t, f.inbox, f.message).Metadata().ReadState(); got != domainmail.ReadStateUnread {
				t.Fatal("mark folder read changed cached read states before reconciliation")
			}
			if !test.wantMarker {
				return
			}
			if _, err := f.workflow.SynchronizeAccount(context.Background(), syncStart, nil); err != nil {
				t.Fatal(err)
			}
			if f.cache.WriteMarker(f.inbox) {
				t.Fatal("complete delta round did not clear the folder marker")
			}
		})
	}
}

func TestMoveMessageDoesNotRefuseUnreadMessages(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	outcome, err := f.workflow.MoveMessage(context.Background(), f.inbox, f.message, f.custom)
	if err != nil || outcome != appmail.ConfirmedAndCached {
		t.Fatalf("MoveMessage() = %v, %v", outcome, err)
	}
	if _, _, stillInSource := f.cache.Entry(f.inbox, f.message); stillInSource {
		t.Fatal("moved message still cached in source")
	}
	f.cached(t, f.custom, f.message)
	if !f.recovery.MailSyncReady() {
		t.Fatal("confirmed move blocked mail writes")
	}
}

func TestMoveIntoDeletedItemsNeedsDeleteCapability(t *testing.T) {
	t.Parallel()
	moveOnly := domainaccount.NewMailCapabilities(domainaccount.MailActionMove, domainaccount.MailActionSetReadState)
	t.Run("known kind", func(t *testing.T) {
		t.Parallel()
		f := newMailFixture(t).synced(t)
		f.provider.Capabilities = moveOnly
		if _, err := f.workflow.MoveMessage(context.Background(), f.inbox, f.message, f.deleted); !errors.Is(err, appshared.ErrUnsupportedOperation) {
			t.Fatalf("MoveMessage(deleted) error = %v, want ErrUnsupportedOperation", err)
		}
		if f.writes() != 0 {
			t.Fatal("refused move reached the provider")
		}
	})
	t.Run("unknown kind resolved by provider", func(t *testing.T) {
		t.Parallel()
		f := newMailFixture(t).synced(t)
		f.provider.Capabilities = moveOnly
		f.provider.WellKnown[domainmail.FolderKindDeletedItems] = f.custom
		if _, err := f.workflow.MoveMessage(context.Background(), f.inbox, f.message, f.custom); !errors.Is(err, appshared.ErrUnsupportedOperation) {
			t.Fatalf("MoveMessage(unknown deleted) error = %v, want ErrUnsupportedOperation", err)
		}
	})
	t.Run("ordinary destination allowed", func(t *testing.T) {
		t.Parallel()
		f := newMailFixture(t).synced(t)
		f.provider.Capabilities = moveOnly
		if _, err := f.workflow.MoveMessage(context.Background(), f.inbox, f.message, f.custom); err != nil {
			t.Fatalf("MoveMessage(custom) error = %v", err)
		}
	})
}

func TestMoveMessageOutcomes(t *testing.T) {
	t.Parallel()
	t.Run("unknown blocks writes until sync", func(t *testing.T) {
		t.Parallel()
		f := newMailFixture(t).synced(t)
		f.provider.MoveFn = func(domainshared.MessageID) (domainshared.MessageID, error) {
			return domainshared.MessageID{}, appmail.ErrMoveOutcomeUnknown
		}
		if _, err := f.workflow.MoveMessage(context.Background(), f.inbox, f.message, f.custom); !errors.Is(err, appmail.ErrMoveOutcomeUnknown) {
			t.Fatalf("MoveMessage() error = %v", err)
		}
		if f.recovery.MailSyncReady() {
			t.Fatal("uncertain move left mail writes allowed")
		}
		if _, err := f.workflow.MoveMessage(context.Background(), f.inbox, f.message, f.custom); !errors.Is(err, appmail.ErrAccountSyncRequired) {
			t.Fatalf("second MoveMessage() error = %v, want ErrAccountSyncRequired", err)
		}
		if f.provider.Count("MoveMessage") != 1 {
			t.Fatal("uncertain move was retried")
		}
	})
	t.Run("rejection keeps writes allowed", func(t *testing.T) {
		t.Parallel()
		f := newMailFixture(t).synced(t)
		f.provider.MoveFn = func(domainshared.MessageID) (domainshared.MessageID, error) {
			return domainshared.MessageID{}, appshared.ErrAccessDenied
		}
		if _, err := f.workflow.MoveMessage(context.Background(), f.inbox, f.message, f.custom); !errors.Is(err, appshared.ErrAccessDenied) {
			t.Fatalf("MoveMessage() error = %v", err)
		}
		if !f.recovery.MailSyncReady() {
			t.Fatal("rejected move blocked mail writes")
		}
	})
	t.Run("cache failure needs sync", func(t *testing.T) {
		t.Parallel()
		f := newMailFixture(t).synced(t)
		f.cache.Fail("MoveCachedMessage", appshared.ErrCacheUnavailable)
		outcome, err := f.workflow.MoveMessage(context.Background(), f.inbox, f.message, f.custom)
		if err != nil || outcome != appmail.ConfirmedNeedsSync {
			t.Fatalf("MoveMessage() = %v, %v", outcome, err)
		}
		if f.recovery.MailSyncReady() {
			t.Fatal("uncached move left mail writes allowed")
		}
	})
	t.Run("same folder", func(t *testing.T) {
		t.Parallel()
		f := newMailFixture(t).synced(t)
		if _, err := f.workflow.MoveMessage(context.Background(), f.inbox, f.message, f.inbox); !errors.Is(err, appmail.ErrInvalidMoveDestination) {
			t.Fatalf("MoveMessage(same) error = %v", err)
		}
	})
}

func TestMoveMessageToWellKnownFolder(t *testing.T) {
	t.Parallel()
	for _, kind := range []domainmail.FolderKind{domainmail.FolderKindArchive, domainmail.FolderKindDeletedItems} {
		t.Run(kind.String(), func(t *testing.T) {
			t.Parallel()
			f := newMailFixture(t).synced(t)
			outcome, err := f.workflow.MoveMessageToWellKnownFolder(context.Background(), f.inbox, f.message, kind)
			if err != nil || outcome.Cache != appmail.ConfirmedAndCached {
				t.Fatalf("MoveMessageToWellKnownFolder() = %+v, %v", outcome, err)
			}
			f.cached(t, outcome.Destination, f.message)
		})
	}
	t.Run("already there", func(t *testing.T) {
		t.Parallel()
		f := newMailFixture(t).synced(t)
		_, err := f.workflow.MoveMessageToWellKnownFolder(context.Background(), f.inbox, f.message, domainmail.FolderKindInbox)
		var wellKnown *appmail.WellKnownFolderError
		if !errors.As(err, &wellKnown) || wellKnown.Kind != domainmail.FolderKindInbox || !errors.Is(err, appmail.ErrAlreadyInWellKnownFolder) {
			t.Fatalf("error = %v, want ErrAlreadyInWellKnownFolder", err)
		}
	})
	t.Run("unavailable", func(t *testing.T) {
		t.Parallel()
		f := newMailFixture(t).synced(t)
		delete(f.provider.WellKnown, domainmail.FolderKindArchive)
		_, err := f.workflow.MoveMessageToWellKnownFolder(context.Background(), f.inbox, f.message, domainmail.FolderKindArchive)
		if !errors.Is(err, appmail.ErrWellKnownFolderUnavailable) || f.writes() != 0 {
			t.Fatalf("error = %v, want ErrWellKnownFolderUnavailable", err)
		}
	})
}

func TestSetJunkStatusMovesBetweenJunkAndInbox(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	outcome, err := f.workflow.SetJunkStatus(context.Background(), f.inbox, f.message, domainmail.JunkStatusJunk)
	if err != nil || outcome.Destination != f.junk {
		t.Fatalf("SetJunkStatus(Junk) = %+v, %v", outcome, err)
	}
	f.cached(t, f.junk, f.message)
	outcome, err = f.workflow.SetJunkStatus(context.Background(), f.junk, f.message, domainmail.JunkStatusNotJunk)
	if err != nil || outcome.Destination != f.inbox {
		t.Fatalf("SetJunkStatus(NotJunk) = %+v, %v", outcome, err)
	}
	f.cached(t, f.inbox, f.message)
	if f.provider.Count("SetJunkStatus") != 2 || f.provider.Count("MoveMessage") != 0 {
		t.Fatal("junk changes did not use the junk provider operation")
	}
}

func TestCopyMessage(t *testing.T) {
	t.Parallel()
	t.Run("confirmed", func(t *testing.T) {
		t.Parallel()
		f := newMailFixture(t).synced(t)
		outcome, err := f.workflow.CopyMessage(context.Background(), f.inbox, f.message, f.custom)
		if err != nil || outcome != appmail.ConfirmedAndCached {
			t.Fatalf("CopyMessage() = %v, %v", outcome, err)
		}
		f.cached(t, f.inbox, f.message)
		f.cached(t, f.custom, applicationtest.MessageID("copy-of-"+f.message.Value()))
	})
	t.Run("same ID is uncertain", func(t *testing.T) {
		t.Parallel()
		f := newMailFixture(t).synced(t)
		f.provider.CopyFn = func(id domainshared.MessageID) (domainshared.MessageID, error) { return id, nil }
		if _, err := f.workflow.CopyMessage(context.Background(), f.inbox, f.message, f.custom); !errors.Is(err, appmail.ErrCopyOutcomeUnknown) {
			t.Fatalf("CopyMessage() error = %v, want ErrCopyOutcomeUnknown", err)
		}
		if f.recovery.MailSyncReady() {
			t.Fatal("uncertain copy left mail writes allowed")
		}
	})
	t.Run("same folder", func(t *testing.T) {
		t.Parallel()
		f := newMailFixture(t).synced(t)
		if _, err := f.workflow.CopyMessage(context.Background(), f.inbox, f.message, f.inbox); !errors.Is(err, appmail.ErrInvalidCopyDestination) {
			t.Fatalf("CopyMessage(same) error = %v", err)
		}
	})
}

func TestOpenMessageFetchesBodyOnceAndCaches(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	f.provider.Body = domainmail.NewMessageBody(domainmail.BodyTypeHTML, `<p>synthetic</p><script>x()</script>`)

	opened, err := f.workflow.OpenMessage(context.Background(), f.inbox, f.message)
	if err != nil || opened.LoadedFromCache() {
		t.Fatalf("OpenMessage() loaded from cache %t, error %v", opened.LoadedFromCache(), err)
	}
	sanitized, ok := opened.Body().HTML()
	if !ok || sanitized.HTML() != "<p>synthetic</p>" {
		t.Fatalf("opened body = %q, %t", sanitized.HTML(), ok)
	}
	if _, body, _ := f.cache.Entry(f.inbox, f.message); !body.IsSome() {
		t.Fatal("fetched body was not cached")
	}
	opened, err = f.workflow.OpenMessage(context.Background(), f.inbox, f.message)
	if err != nil || !opened.LoadedFromCache() || f.provider.Count("FetchMessageContent") != 1 {
		t.Fatalf("second OpenMessage() cached %t, fetches %d, error %v", opened.LoadedFromCache(), f.provider.Count("FetchMessageContent"), err)
	}
	if _, err := f.workflow.OpenMessage(context.Background(), f.inbox, applicationtest.MessageID("missing")); !errors.Is(err, appmail.ErrMessageNotCached) {
		t.Fatalf("OpenMessage(missing) error = %v", err)
	}
}

func TestWorkflowRejectsForeignFolders(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	foreign := applicationtest.FolderRef(applicationtest.AccountID("other"), "inbox")
	if _, err := f.workflow.ListCachedMessages(context.Background(), foreign); !errors.Is(err, appshared.ErrAccountMismatch) {
		t.Fatalf("ListCachedMessages(foreign) error = %v", err)
	}
	if _, err := f.workflow.MoveMessage(context.Background(), f.inbox, f.message, foreign); !errors.Is(err, appshared.ErrAccountMismatch) {
		t.Fatalf("MoveMessage(foreign) error = %v", err)
	}
}

func TestConcurrentMessageWritesNeverOverlapOnAFolder(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	var active, overlaps atomic.Int32
	f.provider.OnWrite = func(string) {
		if active.Add(1) > 1 {
			overlaps.Add(1)
		}
		defer active.Add(-1)
	}
	ctx := context.Background()
	operations := []func() error{
		func() error {
			_, err := f.workflow.SetMessageReadState(ctx, f.inbox, f.message, domainmail.ReadStateRead)
			return err
		},
		func() error {
			_, err := f.workflow.SetMessageFollowUpFlagStatus(ctx, f.inbox, f.message, domainmail.FollowUpFlagged)
			return err
		},
		func() error {
			_, err := f.workflow.CopyMessage(ctx, f.inbox, f.message, f.custom)
			return err
		},
		func() error {
			_, err := f.workflow.MarkFolderRead(ctx, f.inbox)
			return err
		},
		func() error {
			_, err := f.workflow.SynchronizeAccount(ctx, syncStart, nil)
			return err
		},
		func() error {
			_, err := f.workflow.OpenMessage(ctx, f.inbox, f.message)
			return err
		},
	}
	var wg sync.WaitGroup
	for worker := range 48 {
		wg.Go(func() {
			for round := range 20 {
				err := operations[(worker+round)%len(operations)]()
				if err != nil &&
					!errors.Is(err, appshared.ErrOperationInProgress) &&
					!errors.Is(err, appmail.ErrAccountSyncRequired) &&
					!errors.Is(err, appmail.ErrFolderSyncRequired) {
					t.Errorf("unexpected error: %v", err)
				}
			}
		})
	}
	wg.Wait()
	if overlaps.Load() != 0 {
		t.Fatalf("%d provider writes overlapped on one folder", overlaps.Load())
	}
}
