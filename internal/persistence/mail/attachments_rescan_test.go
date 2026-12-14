package mail_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"einfach-mail/internal/application/applicationtest"
	appmail "einfach-mail/internal/application/mail"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

var rescanCutoff = time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)

// rescanFixture is a cache that was last synchronized under an older schema
// and then upgraded: three cached messages with no attachment flag,
// importance, or inference classification, a folder write marker, and a pending send.
type rescanFixture struct {
	env     *mailTestEnv
	inbox   domainmail.FolderReference
	a, b    domainshared.MessageID
	ghost   domainshared.MessageID
	pending domainmail.PendingSend
}

// newUpgradedRescanFixture rewinds a synchronized cache to schema fromSchema
// (20, 21, 22, 24 or 25) and reopens it, so every later migration runs once.
func newUpgradedRescanFixture(t *testing.T, fromSchema int) *rescanFixture {
	t.Helper()
	ctx := context.Background()
	f := &rescanFixture{
		env:   newMailTestEnv(t),
		a:     applicationtest.MessageID("a"),
		b:     applicationtest.MessageID("b"),
		ghost: applicationtest.MessageID("ghost"),
	}
	f.inbox = seedFolder(t, f.env, "inbox")
	state, err := f.env.cache.EnsureFolderSyncState(ctx, f.inbox, rescanCutoff)
	if err != nil {
		t.Fatalf("EnsureFolderSyncState failed: %v", err)
	}
	commitPage(t, f.env, f.inbox, state, []domainmail.DeltaChange{
		upsertWithAttachments(f.a, rescanCutoff.Add(3*time.Hour), nil),
		upsertWithAttachments(f.b, rescanCutoff.Add(2*time.Hour), nil),
		upsertWithAttachments(f.ghost, rescanCutoff.Add(time.Hour), nil),
	}, rescanCutoff.Add(4*time.Hour))

	if err := f.env.cache.RequireFolderWriteSync(ctx, f.inbox); err != nil {
		t.Fatalf("RequireFolderWriteSync failed: %v", err)
	}
	recipient, _ := domainmail.ParseRecipient("ada@example.test")
	subject, _ := domainmail.ParseSubject("Synthetic subject")
	f.pending = domainmail.NewPendingNewMessage(
		f.env.accountID,
		domainmail.SendAttempt{OperationID: domainmail.NewSendOperationID(), CreatedAt: rescanCutoff},
		recipient,
		subject,
	)
	if err := f.env.cache.StagePendingSend(ctx, f.pending); err != nil {
		t.Fatalf("StagePendingSend failed: %v", err)
	}

	// Rewind to what an older cache held, then reopen so the migrations run.
	rewind := []string{
		`DROP TABLE mail_pending_draft_creation`,
		`ALTER TABLE mail_messages DROP COLUMN is_draft`,
		`ALTER TABLE calendar_pending_event_creation DROP COLUMN recurrence_json`,
		`ALTER TABLE mail_folders DROP COLUMN unread_reported_fresh`,
		`DROP TABLE mail_folder_sync_state`,
		`DROP TABLE mail_contacts`,
		`DROP TABLE mail_master_categories`,
		`ALTER TABLE mail_messages DROP COLUMN categories_json`,
		`ALTER TABLE mail_messages DROP COLUMN inference_classification`,
	}
	if fromSchema == 25 {
		// Schema 25 already holds the classification column.
		rewind = rewind[:8]
	}
	rewind = append(rewind, dropCalendarMeetingColumns...)
	if fromSchema < 24 {
		rewind = append(rewind, dropCalendarReminderColumns...)
	}
	if fromSchema < 23 {
		rewind = append(rewind, `DROP TABLE mail_signature`)
	}
	if fromSchema < 22 {
		rewind = append(rewind, `ALTER TABLE mail_messages DROP COLUMN importance`)
	}
	switch fromSchema {
	case 20:
		rewind = append(rewind,
			`ALTER TABLE mail_messages DROP COLUMN has_attachments`,
			`UPDATE mail_account_sync_scope SET query_version = 3`,
		)
	case 21:
		rewind = append(rewind, `UPDATE mail_account_sync_scope SET query_version = 4`)
	case 22, 24:
		rewind = append(rewind, `UPDATE mail_account_sync_scope SET query_version = 5`)
	case 25:
		rewind = append(rewind, `UPDATE mail_account_sync_scope SET query_version = 6`)
	default:
		t.Fatalf("no rewind to schema %d", fromSchema)
	}
	// Migration 32 creates the calendars table; the reopened cache runs it again.
	rewind = append(rewind, `DROP TABLE calendars`)
	rewind = append(rewind, fmt.Sprintf(`PRAGMA user_version = %d`, fromSchema))
	db := f.env.accountDB.DB()
	for _, statement := range rewind {
		if _, err := db.ExecContext(ctx, statement); err != nil {
			t.Fatalf("rewind to schema %d (%s): %v", fromSchema, statement, err)
		}
	}
	f.env.reopen(t)
	return f
}

func (f *rescanFixture) state(t *testing.T) appmail.SyncState {
	t.Helper()
	state, err := f.env.cache.EnsureFolderSyncState(context.Background(), f.inbox, rescanCutoff)
	if err != nil {
		t.Fatalf("EnsureFolderSyncState failed: %v", err)
	}
	return state
}

func (f *rescanFixture) requireVisible(t *testing.T, label string, want map[domainshared.MessageID]domainshared.Option[bool]) {
	t.Helper()
	messages, err := f.env.cache.ListMessages(context.Background(), f.inbox)
	if err != nil || len(messages) != len(want) {
		t.Fatalf("%s: ListMessages = %d messages, %v; want %d", label, len(messages), err, len(want))
	}
	for _, message := range messages {
		wantFlag, ok := want[message.ID()]
		if !ok {
			t.Errorf("%s: unexpected message %s", label, message.ID().Value())
			continue
		}
		if got := message.Metadata().HasAttachments(); got != wantFlag {
			t.Errorf("%s: %s flag = %v, want %v", label, message.ID().Value(), got, wantFlag)
		}
	}
}

func (f *rescanFixture) requireMarkersSurvive(t *testing.T, label string) {
	t.Helper()
	ctx := context.Background()
	if required, err := f.env.cache.FolderWriteSyncRequired(ctx, f.inbox); err != nil || !required {
		t.Errorf("%s: folder write marker = (%v, %v), want it kept until a complete round commits", label, required, err)
	}
	if _, found, err := f.env.cache.LoadPendingSend(ctx, f.env.accountID); err != nil || !found {
		t.Errorf("%s: pending send = (%v, %v), want it kept", label, found, err)
	}
}

// Migration 21 must start a real replacement scan, not just discard the delta
// link: a message the server dropped before the upgrade is pruned by the first
// complete round, and a migrated row shows no paperclip until the scan reaches it.
func TestMigrationStartsAReplacementScanThatPrunesDroppedMessages(t *testing.T) {
	t.Parallel()
	f := newUpgradedRescanFixture(t, 20)
	ctx := context.Background()
	unknown := domainshared.None[bool]()

	state := f.state(t)
	if !state.IsRebuilding() || state.IsSynchronized() || state.Request().IsSome() {
		t.Fatalf("migrated state = %v, want a replacement scan that awaits the initial query", state)
	}
	f.requireVisible(t, "after the upgrade", map[domainshared.MessageID]domainshared.Option[bool]{
		f.a: unknown, f.b: unknown, f.ghost: unknown,
	})
	f.requireMarkersSurvive(t, "after the upgrade")

	done := domainmail.NewDeltaPage(
		[]domainmail.DeltaChange{
			upsertWithAttachments(f.a, rescanCutoff.Add(3*time.Hour), optionalFlag(domainshared.Some(true))),
			upsertWithAttachments(f.b, rescanCutoff.Add(2*time.Hour), optionalFlag(domainshared.Some(false))),
		},
		domainmail.CompletedDeltaRound(domainmail.NewDeltaLink("https://example.test/delta-new")),
	)
	final, err := f.env.cache.CommitMessageDeltaPage(ctx, f.inbox, state, done, rescanCutoff.Add(5*time.Hour))
	if err != nil {
		t.Fatalf("complete round failed: %v", err)
	}
	if final.IsRebuilding() || !final.IsSynchronized() {
		t.Fatalf("final state = %v, want synchronized and not rebuilding", final)
	}
	f.requireVisible(t, "after the complete round", map[domainshared.MessageID]domainshared.Option[bool]{
		f.a: domainshared.Some(true), f.b: domainshared.Some(false),
	})
	if _, err := f.env.cache.ListMessages(ctx, f.inbox); err != nil {
		t.Fatal(err)
	}
	if _, found, err := f.env.cache.LoadPendingSend(ctx, f.env.accountID); err != nil || !found {
		t.Errorf("pending send after the scan = (%v, %v), want it kept", found, err)
	}
}

// An interrupted scan prunes nothing and resumes where it stopped, even after
// the cache is reopened.
func TestInterruptedMigrationScanPrunesNothingAndResumes(t *testing.T) {
	t.Parallel()
	f := newUpgradedRescanFixture(t, 20)
	ctx := context.Background()
	unknown := domainshared.None[bool]()

	first := domainmail.NewDeltaPage(
		[]domainmail.DeltaChange{
			upsertWithAttachments(f.a, rescanCutoff.Add(3*time.Hour), optionalFlag(domainshared.Some(true))),
		},
		domainmail.NextDeltaPage(domainmail.NewDeltaLink("https://example.test/page-2")),
	)
	interrupted, err := f.env.cache.CommitMessageDeltaPage(ctx, f.inbox, f.state(t), first, rescanCutoff.Add(5*time.Hour))
	if err != nil {
		t.Fatalf("first page failed: %v", err)
	}
	if !interrupted.IsRebuilding() || !interrupted.NextLink().IsSome() {
		t.Fatalf("state after the first page = %v, want a scan resuming at its next link", interrupted)
	}
	f.requireVisible(t, "mid-scan", map[domainshared.MessageID]domainshared.Option[bool]{
		f.a: domainshared.Some(true), f.b: unknown, f.ghost: unknown,
	})

	f.env.reopen(t)
	resumed := f.state(t)
	if !resumed.IsRebuilding() || resumed.Request() != interrupted.NextLink() {
		t.Fatalf("state after reopening = %v, want the scan to resume at %v", resumed, interrupted.NextLink())
	}
	f.requireVisible(t, "after reopening mid-scan", map[domainshared.MessageID]domainshared.Option[bool]{
		f.a: domainshared.Some(true), f.b: unknown, f.ghost: unknown,
	})
	f.requireMarkersSurvive(t, "after reopening mid-scan")

	last := domainmail.NewDeltaPage(
		[]domainmail.DeltaChange{
			upsertWithAttachments(f.b, rescanCutoff.Add(2*time.Hour), optionalFlag(domainshared.Some(false))),
		},
		domainmail.CompletedDeltaRound(domainmail.NewDeltaLink("https://example.test/delta-new")),
	)
	if _, err := f.env.cache.CommitMessageDeltaPage(ctx, f.inbox, resumed, last, rescanCutoff.Add(6*time.Hour)); err != nil {
		t.Fatalf("last page failed: %v", err)
	}
	f.requireVisible(t, "after the resumed scan completes", map[domainshared.MessageID]domainshared.Option[bool]{
		f.a: domainshared.Some(true), f.b: domainshared.Some(false),
	})
}

// dropCalendarReminderColumns undoes the calendar columns migration 24 adds, so
// a rewound cache re-runs that migration when it reopens.
var dropCalendarReminderColumns = []string{
	`ALTER TABLE calendar_events DROP COLUMN reminder_minutes`,
	`ALTER TABLE calendar_events DROP COLUMN is_online_meeting`,
	`ALTER TABLE calendar_events DROP COLUMN online_meeting_provider`,
	`ALTER TABLE calendar_event_rebuild DROP COLUMN reminder_minutes`,
	`ALTER TABLE calendar_event_rebuild DROP COLUMN is_online_meeting`,
	`ALTER TABLE calendar_event_rebuild DROP COLUMN online_meeting_provider`,
	`ALTER TABLE calendar_series_template DROP COLUMN reminder_minutes`,
	`ALTER TABLE calendar_series_template DROP COLUMN is_online_meeting`,
	`ALTER TABLE calendar_series_template DROP COLUMN online_meeting_provider`,
	`ALTER TABLE calendar_pending_event_creation DROP COLUMN reminder_mode`,
	`ALTER TABLE calendar_pending_event_creation DROP COLUMN reminder_minutes`,
	`ALTER TABLE calendar_pending_event_creation DROP COLUMN online_meeting_mode`,
	`ALTER TABLE calendar_pending_event_creation DROP COLUMN online_meeting_provider`,
}

// dropCalendarMeetingColumns undoes the calendar columns migration 30 adds.
var dropCalendarMeetingColumns = []string{
	`ALTER TABLE calendar_pending_event_creation DROP COLUMN attendees_json`,
	`ALTER TABLE calendar_events DROP COLUMN is_organizer`,
	`ALTER TABLE calendar_events DROP COLUMN organizer_json`,
	`ALTER TABLE calendar_events DROP COLUMN attendees_json`,
	`ALTER TABLE calendar_events DROP COLUMN my_response`,
	`ALTER TABLE calendar_events DROP COLUMN response_requested`,
	`ALTER TABLE calendar_events DROP COLUMN is_cancelled`,
	`ALTER TABLE calendar_event_rebuild DROP COLUMN is_organizer`,
	`ALTER TABLE calendar_event_rebuild DROP COLUMN organizer_json`,
	`ALTER TABLE calendar_event_rebuild DROP COLUMN attendees_json`,
	`ALTER TABLE calendar_event_rebuild DROP COLUMN my_response`,
	`ALTER TABLE calendar_event_rebuild DROP COLUMN response_requested`,
	`ALTER TABLE calendar_event_rebuild DROP COLUMN is_cancelled`,
	`ALTER TABLE calendar_series_template DROP COLUMN is_organizer`,
	`ALTER TABLE calendar_series_template DROP COLUMN organizer_json`,
	`ALTER TABLE calendar_series_template DROP COLUMN attendees_json`,
	`ALTER TABLE calendar_series_template DROP COLUMN my_response`,
	`ALTER TABLE calendar_series_template DROP COLUMN response_requested`,
	`ALTER TABLE calendar_series_template DROP COLUMN is_cancelled`,
}
