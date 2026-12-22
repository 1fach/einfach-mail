package mail_test

import (
	"context"
	"testing"
	"time"

	"einfach-mail/internal/application/applicationtest"
	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

// Compile-time checks that the fakes implement the ports.
var (
	_ appmail.MailCache    = (*applicationtest.MailCache)(nil)
	_ appmail.MailProvider = (*applicationtest.MailProvider)(nil)
)

var syncStart = time.Date(2030, 4, 1, 12, 0, 0, 0, time.UTC)

// mailFixture is one account with Inbox, Archive, Deleted Items, Junk Email,
// an ordinary folder "custom", and its child "child".
type mailFixture struct {
	account                                     domainshared.AccountID
	root, inbox, archive, deleted, junk, custom domainmail.FolderReference
	child                                       domainmail.FolderReference
	message                                     domainshared.MessageID

	provider     *applicationtest.MailProvider
	cache        *applicationtest.MailCache
	reservations *appshared.ReservationRegistry
	recovery     *appshared.AccountRecovery
	workflow     *appmail.MailWorkflow
}

func newMailFixture(t *testing.T) *mailFixture {
	t.Helper()
	account := applicationtest.AccountID("mail")
	f := &mailFixture{
		account: account,
		root:    applicationtest.FolderRef(account, "root"),
		inbox:   applicationtest.FolderRef(account, "inbox"),
		archive: applicationtest.FolderRef(account, "archive"),
		deleted: applicationtest.FolderRef(account, "deleted"),
		junk:    applicationtest.FolderRef(account, "junk"),
		custom:  applicationtest.FolderRef(account, "custom"),
		child:   applicationtest.FolderRef(account, "child"),
		message: applicationtest.MessageID("one"),

		provider:     applicationtest.NewMailProvider(),
		cache:        applicationtest.NewMailCache(account),
		reservations: appshared.NewReservationRegistry(),
		recovery:     appshared.NewAccountRecovery(),
	}
	f.provider.Folders = []domainmail.Folder{
		applicationtest.Folder(f.inbox, domainshared.Some(domainmail.FolderKindInbox)),
		applicationtest.Folder(f.archive, domainshared.Some(domainmail.FolderKindArchive)),
		applicationtest.Folder(f.deleted, domainshared.Some(domainmail.FolderKindDeletedItems)),
		applicationtest.Folder(f.junk, domainshared.Some(domainmail.FolderKindJunkEmail)),
		applicationtest.Folder(f.custom, domainshared.None[domainmail.FolderKind]()),
		applicationtest.ChildFolder(f.child, f.custom),
	}
	f.provider.WellKnown = map[domainmail.FolderKind]domainmail.FolderReference{
		domainmail.FolderKindInbox:        f.inbox,
		domainmail.FolderKindArchive:      f.archive,
		domainmail.FolderKindDeletedItems: f.deleted,
		domainmail.FolderKindJunkEmail:    f.junk,
	}
	f.provider.Kinds = func() (domainmail.FolderKindResolution, error) { return f.kinds(), nil }
	f.provider.Hierarchy = func() (appmail.FolderHierarchySnapshot, error) { return f.hierarchy(t), nil }
	f.workflow = appmail.NewMailWorkflow(account, f.provider, f.cache, f.reservations, f.recovery)
	return f
}

func (f *mailFixture) kinds() domainmail.FolderKindResolution {
	var resolution domainmail.FolderKindResolution
	for kind, folder := range f.provider.WellKnown {
		resolution.Assign(kind, folder.FolderID())
	}
	if _, hasSent := f.provider.WellKnown[domainmail.FolderKindSentItems]; !hasSent {
		resolution.ConfirmAbsent(domainmail.FolderKindSentItems)
	}
	if _, hasDrafts := f.provider.WellKnown[domainmail.FolderKindDrafts]; !hasDrafts {
		resolution.ConfirmAbsent(domainmail.FolderKindDrafts)
	}
	return resolution
}

func (f *mailFixture) hierarchy(t *testing.T, omit ...domainmail.FolderReference) appmail.FolderHierarchySnapshot {
	t.Helper()
	var entries []appmail.FolderHierarchyEntry
	for _, folder := range f.provider.Folders {
		omitted := false
		for _, reference := range omit {
			omitted = omitted || reference == folder.Reference()
		}
		if !omitted {
			entries = append(entries, appmail.NewFolderHierarchyEntry(
				folder.Reference(), folder.Parent(), false, appmail.FolderEntryOrdinaryMail,
			))
		}
	}
	snapshot, err := appmail.NewFolderHierarchySnapshot(f.account, f.root, entries)
	if err != nil {
		t.Fatalf("NewFolderHierarchySnapshot() error = %v", err)
	}
	return snapshot
}

// synced runs a successful account sync and caches an unread inbox message.
func (f *mailFixture) synced(t *testing.T) *mailFixture {
	t.Helper()
	if _, err := f.workflow.SynchronizeAccount(context.Background(), syncStart, nil); err != nil {
		t.Fatalf("SynchronizeAccount() error = %v", err)
	}
	f.cache.SeedMessage(
		applicationtest.Message(f.inbox, f.message, domainmail.ReadStateUnread),
		domainshared.None[domainmail.MessageBody](),
	)
	return f
}

// writes returns how many provider writes ran.
func (f *mailFixture) writes() int {
	count := 0
	for _, call := range f.provider.Calls() {
		switch call {
		case "SetMessageReadState", "SetMessageFollowUpFlagStatus", "MarkFolderRead", "MoveMessage",
			"CopyMessage", "SetJunkStatus", "CreateFolder", "RenameFolder", "MoveFolder", "SendMail",
			"ReplyToMessage", "CreateReplyAllDraft", "CreateForwardDraft", "SendDraft", "PermanentDeleteMessage",
			"SetMessageInferenceClassification", "SetSenderInferenceClassificationOverride", "SetMessageCategories",
			"DeleteFolder", "EmptyFolderToDeletedItems", "EmptyFolder":
			count++
		}
	}
	return count
}

func (f *mailFixture) cached(t *testing.T, folder domainmail.FolderReference, id domainshared.MessageID) domainmail.Message {
	t.Helper()
	message, _, found := f.cache.Entry(folder, id)
	if !found {
		t.Fatalf("message not cached in %v", folder.FolderID().Value())
	}
	return message
}

func deltaPage(link string, complete bool, responseBytes int, changes ...domainmail.DeltaChange) applicationtest.DeltaStep {
	progress := domainmail.NextDeltaPage(domainmail.NewDeltaLink(link))
	if complete {
		progress = domainmail.CompletedDeltaRound(domainmail.NewDeltaLink(link))
	}
	return applicationtest.DeltaStep{
		Response: appmail.NewDeltaPageResponse(domainmail.NewDeltaPage(changes, progress), responseBytes),
	}
}

func deltaReset(link string) applicationtest.DeltaStep {
	return applicationtest.DeltaStep{Response: appmail.NewDeltaResetResponse(domainmail.NewDeltaLink(link))}
}
