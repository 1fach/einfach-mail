package mail

import (
	"context"
	"sync"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	appaccount "einfach-mail/internal/application/account"
	"einfach-mail/internal/application/applicationtest"
	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/ui/components"
)

// featurePaneContract mirrors workspace.FeaturePane without importing
// workspace.
type featurePaneContract interface {
	BuildContent(mode func() components.NavigationMode)
	BuildPrimaryAction()
	BuildNavigation()
	CanNavigateAway() bool
	SetAccount(appaccount.ConnectedAccount)
	Close()
}

var _ featurePaneContract = (*View)(nil)

type mailTestHarness struct {
	accountID  domainshared.AccountID
	account    appaccount.ConnectedAccount
	cache      *applicationtest.MailCache
	provider   *applicationtest.MailProvider
	workflow   *appmail.MailWorkflow
	view       *View
	permMu     sync.Mutex
	permReqs   []appaccount.PermissionRequest
	inboxRef   domainmail.FolderReference
	draftsRef  domainmail.FolderReference
	sentRef    domainmail.FolderReference
	archiveRef domainmail.FolderReference
	junkRef    domainmail.FolderReference
	deletedRef domainmail.FolderReference
	customRef  domainmail.FolderReference
	nestedRef  domainmail.FolderReference
	now        time.Time

	reservations *appshared.ReservationRegistry
}

func newMailTestHarness(t *testing.T, caps domainaccount.Capabilities, aliases ...string) *mailTestHarness {
	t.Helper()
	accID := applicationtest.AccountID("mail-ui")
	profile, err := domainaccount.NewProfile(accID, domainaccount.Identity{
		DisplayName:       "Ada Example",
		MailboxAddress:    "ada@example.test",
		UserPrincipalName: "ada@tenant.example.test",
		Aliases:           aliases,
	}, caps)
	if err != nil {
		t.Fatalf("new profile: %v", err)
	}
	acc := appaccount.ConnectedAccount{
		Profile:      profile,
		ProviderKind: appaccount.ProviderMicrosoftGraph,
	}

	inboxRef := applicationtest.FolderRef(accID, "inbox")
	draftsRef := applicationtest.FolderRef(accID, "drafts")
	sentRef := applicationtest.FolderRef(accID, "sent")
	archiveRef := applicationtest.FolderRef(accID, "archive")
	junkRef := applicationtest.FolderRef(accID, "junk")
	deletedRef := applicationtest.FolderRef(accID, "deleted")
	customRef := applicationtest.FolderRef(accID, "projects")
	nestedRef := applicationtest.FolderRef(accID, "alpha")

	folders := []domainmail.Folder{
		makeTestFolder(deletedRef, nil, "Deleted Items", domainshared.Some(domainmail.FolderKindDeletedItems), 0),
		makeTestFolder(customRef, nil, "Projects", domainshared.None[domainmail.FolderKind](), 1),
		makeTestFolder(nestedRef, &customRef, "Alpha", domainshared.None[domainmail.FolderKind](), 0),
		makeTestFolder(junkRef, nil, "Junk Email", domainshared.Some(domainmail.FolderKindJunkEmail), 2),
		makeTestFolder(archiveRef, nil, "Archive", domainshared.Some(domainmail.FolderKindArchive), 0),
		makeTestFolder(sentRef, nil, "Sent Items", domainshared.Some(domainmail.FolderKindSentItems), 0),
		makeTestFolder(draftsRef, nil, "Drafts", domainshared.Some(domainmail.FolderKindDrafts), 1),
		makeTestFolder(inboxRef, nil, "Inbox", domainshared.Some(domainmail.FolderKindInbox), 3),
	}

	cache := applicationtest.NewMailCache(accID)
	cache.SeedFolders(folders...)
	provider := applicationtest.NewMailProvider()
	provider.Capabilities = caps.Mail()
	provider.Senders = profile.VerifiedSenders()
	provider.Folders = folders
	provider.WellKnown = map[domainmail.FolderKind]domainmail.FolderReference{
		domainmail.FolderKindInbox:        inboxRef,
		domainmail.FolderKindDrafts:       draftsRef,
		domainmail.FolderKindSentItems:    sentRef,
		domainmail.FolderKindArchive:      archiveRef,
		domainmail.FolderKindJunkEmail:    junkRef,
		domainmail.FolderKindDeletedItems: deletedRef,
	}
	provider.Kinds = func() (domainmail.FolderKindResolution, error) {
		var res domainmail.FolderKindResolution
		res.Assign(domainmail.FolderKindInbox, inboxRef.FolderID())
		res.Assign(domainmail.FolderKindDrafts, draftsRef.FolderID())
		res.Assign(domainmail.FolderKindSentItems, sentRef.FolderID())
		res.Assign(domainmail.FolderKindArchive, archiveRef.FolderID())
		res.Assign(domainmail.FolderKindJunkEmail, junkRef.FolderID())
		res.Assign(domainmail.FolderKindDeletedItems, deletedRef.FolderID())
		return res, nil
	}
	provider.Hierarchy = func() (appmail.FolderHierarchySnapshot, error) {
		root := applicationtest.FolderRef(accID, "root")
		entries := []appmail.FolderHierarchyEntry{
			appmail.NewFolderHierarchyEntry(inboxRef, domainshared.None[domainmail.FolderReference](), false, appmail.FolderEntryOrdinaryMail),
			appmail.NewFolderHierarchyEntry(draftsRef, domainshared.None[domainmail.FolderReference](), false, appmail.FolderEntryOrdinaryMail),
			appmail.NewFolderHierarchyEntry(sentRef, domainshared.None[domainmail.FolderReference](), false, appmail.FolderEntryOrdinaryMail),
			appmail.NewFolderHierarchyEntry(archiveRef, domainshared.None[domainmail.FolderReference](), false, appmail.FolderEntryOrdinaryMail),
			appmail.NewFolderHierarchyEntry(junkRef, domainshared.None[domainmail.FolderReference](), false, appmail.FolderEntryOrdinaryMail),
			appmail.NewFolderHierarchyEntry(deletedRef, domainshared.None[domainmail.FolderReference](), false, appmail.FolderEntryOrdinaryMail),
			appmail.NewFolderHierarchyEntry(customRef, domainshared.None[domainmail.FolderReference](), false, appmail.FolderEntryOrdinaryMail),
			appmail.NewFolderHierarchyEntry(nestedRef, domainshared.Some(customRef), false, appmail.FolderEntryOrdinaryMail),
		}
		return appmail.NewFolderHierarchySnapshot(accID, root, entries)
	}

	reservations := appshared.NewReservationRegistry()
	recovery := appshared.NewAccountRecovery()
	wf := appmail.NewMailWorkflow(accID, provider, cache, reservations, recovery)

	now := time.Date(2026, 12, 4, 15, 0, 0, 0, time.UTC)
	h := &mailTestHarness{
		accountID:  accID,
		account:    acc,
		cache:      cache,
		provider:   provider,
		workflow:   wf,
		inboxRef:   inboxRef,
		draftsRef:  draftsRef,
		sentRef:    sentRef,
		archiveRef: archiveRef,
		junkRef:    junkRef,
		deletedRef: deletedRef,
		customRef:  customRef,
		nestedRef:  nestedRef,
		now:        now,

		reservations: reservations,
	}
	clock := components.ClockAt(time.UTC, now)
	h.view = NewView(Options{
		Account:  acc,
		Workflow: wf,
		RequestPermission: func(req appaccount.PermissionRequest) {
			h.permMu.Lock()
			h.permReqs = append(h.permReqs, req)
			h.permMu.Unlock()
		},
		Clock:           &clock,
		SkipInitialLoad: true,
	})
	return h
}

func allMailCapabilities() domainaccount.Capabilities {
	var actions []domainaccount.MailAction
	for a := domainaccount.MailActionSetReadState; a <= domainaccount.MailActionMoveFolder; a++ {
		actions = append(actions, a)
	}
	actions = append(actions, domainaccount.MailActionDeleteFolder, domainaccount.MailActionEmptyFolder)
	return domainaccount.NewCapabilities(
		domainaccount.NewMailCapabilities(actions...),
		domainaccount.ViewOnlyCalendarCapabilities(),
	).WithWritePermissionReview()
}

func makeTestFolder(
	ref domainmail.FolderReference,
	parent *domainmail.FolderReference,
	name string,
	kind domainshared.Option[domainmail.FolderKind],
	unread uint32,
) domainmail.Folder {
	var p domainshared.Option[domainmail.FolderReference]
	if parent != nil {
		p = domainshared.Some(*parent)
	}
	f := applicationtest.Must(domainmail.NewFolder(ref, p, name)).WithKind(kind)
	if unread > 0 {
		f = f.WithUnreadCount(domainshared.Some(domainmail.UnreadCount(unread)))
	}
	return f
}

func makeTestMessage(
	folder domainmail.FolderReference,
	idName string,
	fromName string,
	fromAddr string,
	subject string,
	preview string,
	receivedAt time.Time,
	readState domainmail.ReadState,
	flag domainshared.Option[domainmail.FollowUpFlagStatus],
) domainmail.Message {
	id := applicationtest.MessageID(idName)
	var dn domainshared.Option[string]
	if fromName != "" {
		dn = domainshared.Some(fromName)
	}
	from := applicationtest.Must(domainmail.NewMailbox(fromAddr, dn))
	origin := domainmail.NewMessageOrigin(domainshared.Some(from), domainshared.Some(from))
	meta := domainmail.NewMessageMetadata(origin, receivedAt, readState).
		WithSubject(domainshared.Some(subject)).
		WithFollowUpFlagStatus(flag)
	if pv, ok := domainmail.PreviewFromUntrusted(preview); ok {
		meta = meta.WithPreview(domainshared.Some(pv))
	}
	return domainmail.NewMessage(folder, id, meta)
}

func (h *mailTestHarness) renderShell() {
	installTheme()
	size := ui.Current().Size()
	mode := func() components.NavigationMode { return components.NavigationModeFor(size.Get().Width) }
	ui.Row().Key("test-shell").Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.Show(func() bool { return mode() == components.NavExpanded }, func() {
			ui.Column().Key("test-nav").Style(s.Width(components.ExpandedPaneWidth), s.NoShrink(true)).Children(func() {
				h.view.BuildPrimaryAction()
				h.view.BuildNavigation()
			})
		})
		ui.Column().Key("test-content").Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill)).Children(func() {
			h.view.BuildContent(mode)
		})
	})
	components.FeedbackHost()
}

func (h *mailTestHarness) permissionRequests() []appaccount.PermissionRequest {
	h.permMu.Lock()
	defer h.permMu.Unlock()
	out := make([]appaccount.PermissionRequest, len(h.permReqs))
	copy(out, h.permReqs)
	return out
}

func waitMailUntil(t *testing.T, tt *ui.Tester, cond func() bool, desc string) {
	t.Helper()
	waitMailUntilWithin(t, tt, 3*time.Second, cond, desc)
}

// waitMailUntilWithin is for slow background work, such as sanitizing a
// multi-megabyte body under the race detector.
func waitMailUntilWithin(t *testing.T, tt *ui.Tester, timeout time.Duration, cond func() bool, desc string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		tt.Frame()
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s; texts=%q", desc, tt.Texts())
}

// settleMotion runs frames until nothing animates, so that a control that
// slides or fades in is whole and in place before a click or a read of pixels.
// The tester's frames advance its own clock, so it takes no wall time.
func settleMotion(t *testing.T, tt *ui.Tester) {
	t.Helper()
	for range 600 {
		tt.Frame()
		if !tt.FrameRequested() {
			return
		}
	}
	t.Fatalf("the window never stopped moving; texts=%q", tt.Texts())
}

// waitSynced also starts the initial load when it was skipped.
func (h *mailTestHarness) waitSynced(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if h.view.syncStatus == syncIdle && !h.view.syncTaskActive {
		h.view.commit(h.view.loadCacheAndSync)
	}
	waitMailUntil(t, tt, func() bool {
		return h.view.syncStatus == syncUpToDate && !h.view.syncTaskActive
	}, "initial mail sync to finish")
}

// waitFolderOpened is needed because a picked folder's commands are disabled
// until its messages are listed.
func (h *mailTestHarness) waitFolderOpened(t *testing.T, tt *ui.Tester) {
	t.Helper()
	waitMailUntil(t, tt, func() bool { return h.view.listState == listReady }, "the picked folder to open")
	tt.Frame()
}

type blockingMailProvider struct {
	*applicationtest.MailProvider
	syncStarted chan struct{}
	syncGate    chan struct{}
}

func (p *blockingMailProvider) ListFolders(ctx context.Context, acc domainshared.AccountID) ([]domainmail.Folder, error) {
	if p.syncStarted != nil {
		select {
		case p.syncStarted <- struct{}{}:
		default:
		}
	}
	if p.syncGate != nil {
		select {
		case <-p.syncGate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return p.MailProvider.ListFolders(ctx, acc)
}
