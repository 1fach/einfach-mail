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

// upsertState creates a complete synthetic message with the given read state.
func upsertState(id domainshared.MessageID, state domainmail.ReadState) domainmail.DeltaChange {
	from := applicationtest.Must(domainmail.NewMailbox("sender@example.test", domainshared.Some("Sender")))
	var patch domainmail.MessageMetadataPatch
	patch.SetSubject(domainshared.Some("Synthetic subject"))
	patch.SetFrom(domainshared.Some(from))
	patch.SetSender(domainshared.Some(from))
	patch.SetReceivedAt(time.Date(2030, 1, 7, 9, 0, 0, 0, time.UTC))
	patch.SetReadState(state)
	return domainmail.NewUpsertChange(id, patch)
}

func (f *mailFixture) deltas(folder domainmail.FolderReference, steps ...applicationtest.DeltaStep) {
	f.provider.Deltas = map[domainmail.FolderReference][]applicationtest.DeltaStep{folder: steps}
}

// syncOnce runs one account sync and fails on error.
func (f *mailFixture) syncOnce(t *testing.T) appmail.SyncReport {
	t.Helper()
	report, err := f.workflow.SynchronizeAccount(context.Background(), syncStart, nil)
	if err != nil {
		t.Fatalf("SynchronizeAccount() error = %v", err)
	}
	return report
}

func arrivedIDs(report appmail.SyncReport) []domainshared.MessageID {
	var ids []domainshared.MessageID
	for _, arrived := range report.NewInboxMessages {
		ids = append(ids, arrived.Message.ID())
	}
	return ids
}

func requireArrivals(t *testing.T, report appmail.SyncReport, want ...domainshared.MessageID) {
	t.Helper()
	got := arrivedIDs(report)
	if len(got) != len(want) {
		t.Fatalf("new inbox arrivals = %d, want %d", len(got), len(want))
	}
	for index := range want {
		if got[index] != want[index] {
			t.Fatalf("arrival %d = %v, want %v", index, got[index], want[index])
		}
	}
}

func TestSynchronizeAccountInitialSyncEmitsNoArrivals(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t)
	f.deltas(f.inbox, deltaPage("done", true, 100, applicationtest.UpsertChange(applicationtest.MessageID("backfill"))))
	requireArrivals(t, f.syncOnce(t))
}

func TestSynchronizeAccountEmitsUnreadInboxArrivalOnce(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	fresh := applicationtest.MessageID("fresh")
	f.deltas(f.inbox, deltaPage("d2", true, 100, upsertState(fresh, domainmail.ReadStateUnread)))
	report := f.syncOnce(t)
	requireArrivals(t, report, fresh)
	if report.NewInboxMessages[0].Folder != f.inbox {
		t.Fatal("arrival does not name the Inbox")
	}
	requireArrivals(t, f.syncOnce(t))
}

func TestSynchronizeAccountIgnoresReadNonInboxAndUpdatedMessages(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	f.provider.Deltas = map[domainmail.FolderReference][]applicationtest.DeltaStep{
		f.inbox: {deltaPage("d2", true, 100,
			upsertState(applicationtest.MessageID("read-arrival"), domainmail.ReadStateRead),
			upsertState(f.message, domainmail.ReadStateUnread),
		)},
		f.archive: {deltaPage("a2", true, 100, upsertState(applicationtest.MessageID("archived"), domainmail.ReadStateUnread))},
		f.junk:    {deltaPage("j2", true, 100, upsertState(applicationtest.MessageID("junked"), domainmail.ReadStateUnread))},
	}
	requireArrivals(t, f.syncOnce(t))
}

func TestSynchronizeAccountEmitsEveryUnreadArrivalInOneReport(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	one, two := applicationtest.MessageID("one-new"), applicationtest.MessageID("two-new")
	f.deltas(f.inbox, deltaPage("d2", false, 100, upsertState(one, domainmail.ReadStateUnread)),
		deltaPage("d3", true, 100, upsertState(two, domainmail.ReadStateUnread)))
	requireArrivals(t, f.syncOnce(t), one, two)
}

func TestSynchronizeAccountSuppressesArrivalsDuringRebuild(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	f.deltas(f.inbox, deltaReset("reset-1"),
		deltaPage("done", true, 100, upsertState(applicationtest.MessageID("replacement"), domainmail.ReadStateUnread)))
	requireArrivals(t, f.syncOnce(t))
	if f.cache.Count("BeginMessageFullResync") != 1 {
		t.Fatal("reset did not rebuild")
	}
}

func TestSynchronizeAccountSuppressesArrivalsOfResumedRebuild(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	f.deltas(f.inbox, deltaReset("reset-1"),
		deltaPage("next", false, 100, upsertState(applicationtest.MessageID("page-one"), domainmail.ReadStateUnread)),
		applicationtest.DeltaStep{Err: appshared.ErrServiceUnavailable})
	if _, err := f.workflow.SynchronizeAccount(context.Background(), syncStart, nil); !errors.Is(err, appshared.ErrServiceUnavailable) {
		t.Fatalf("SynchronizeAccount() error = %v", err)
	}
	f.deltas(f.inbox, deltaPage("done", true, 100, upsertState(applicationtest.MessageID("page-two"), domainmail.ReadStateUnread)))
	requireArrivals(t, f.syncOnce(t))
}

func TestSynchronizeAccountFindsInboxWhenKindsResolveDuringSync(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t)
	for index, folder := range f.provider.Folders {
		f.provider.Folders[index] = folder.WithKind(domainshared.None[domainmail.FolderKind]())
	}
	f.provider.Kinds = func() (domainmail.FolderKindResolution, error) {
		return domainmail.FolderKindResolution{}, appshared.ErrServiceUnavailable
	}
	f.syncOnce(t)
	f.provider.Kinds = func() (domainmail.FolderKindResolution, error) { return f.kinds(), nil }
	fresh := applicationtest.MessageID("fresh")
	f.deltas(f.inbox, deltaPage("d2", true, 100, upsertState(fresh, domainmail.ReadStateUnread)))
	requireArrivals(t, f.syncOnce(t), fresh)
}

func TestSynchronizeAccountKeepsInboxArrivalsWhenLaterFolderFails(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	fresh := applicationtest.MessageID("fresh")
	f.provider.Deltas = map[domainmail.FolderReference][]applicationtest.DeltaStep{
		f.inbox:   {deltaPage("d2", true, 100, upsertState(fresh, domainmail.ReadStateUnread))},
		f.archive: {{Err: appshared.ErrServiceUnavailable}},
	}
	report, err := f.workflow.SynchronizeAccount(context.Background(), syncStart, nil)
	if !errors.Is(err, appshared.ErrServiceUnavailable) {
		t.Fatalf("SynchronizeAccount() error = %v", err)
	}
	requireArrivals(t, report, fresh)
	if f.recovery.MailSyncReady() {
		t.Fatal("failed sync allowed mail writes")
	}
}

func TestSynchronizeAccountNeverReportsTheSameMessageTwice(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	fresh := applicationtest.MessageID("fresh")
	f.deltas(f.inbox, deltaPage("d2", true, 100, upsertState(fresh, domainmail.ReadStateUnread)))
	requireArrivals(t, f.syncOnce(t), fresh)
	f.deltas(f.inbox, deltaPage("d3", true, 100, domainmail.NewRemovedChange(fresh)))
	requireArrivals(t, f.syncOnce(t))
	f.deltas(f.inbox, deltaPage("d4", true, 100, upsertState(fresh, domainmail.ReadStateUnread)))
	requireArrivals(t, f.syncOnce(t))
}
