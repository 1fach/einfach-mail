package mail

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/application/applicationtest"
	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

type fakeDesktopNotifier struct {
	mu          sync.Mutex
	notified    []appmail.NewMailNotification
	hadDeadline []bool
	err         error
	release     chan struct{}
	cleared     int
}

func (f *fakeDesktopNotifier) Supported() bool { return true }

func (f *fakeDesktopNotifier) Notify(ctx context.Context, n appmail.NewMailNotification) error {
	if f.release != nil {
		<-f.release
	}
	_, deadline := ctx.Deadline()
	f.mu.Lock()
	defer f.mu.Unlock()
	f.notified = append(f.notified, n)
	f.hadDeadline = append(f.hadDeadline, deadline)
	return f.err
}

func (f *fakeDesktopNotifier) ClearAll() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cleared++
}

func (f *fakeDesktopNotifier) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.notified)
}

func (f *fakeDesktopNotifier) last() appmail.NewMailNotification {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.notified[len(f.notified)-1]
}

// liveMode is a notification mode the test changes while the view runs.
type liveMode struct {
	mu   sync.Mutex
	mode appmail.NotificationDetail
}

func (m *liveMode) get() appmail.NotificationDetail {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.mode
}

func (m *liveMode) set(mode appmail.NotificationDetail) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.mode = mode
}

// queueArrival queues one unread Inbox message from a named sender.
func (h *mailTestHarness) queueArrival(link, idName, sender, subject string) {
	from := applicationtest.Must(domainmail.NewMailbox(sender+"@example.test", domainshared.Some(sender)))
	var patch domainmail.MessageMetadataPatch
	patch.SetSubject(domainshared.Some(subject))
	patch.SetFrom(domainshared.Some(from))
	patch.SetSender(domainshared.Some(from))
	patch.SetReceivedAt(h.now)
	patch.SetReadState(domainmail.ReadStateUnread)
	progress := domainmail.CompletedDeltaRound(domainmail.NewDeltaLink(link))
	page := domainmail.NewDeltaPage([]domainmail.DeltaChange{
		domainmail.NewUpsertChange(applicationtest.MessageID(idName), patch),
	}, progress)
	h.provider.Deltas = map[domainmail.FolderReference][]applicationtest.DeltaStep{
		h.inboxRef: {{Response: appmail.NewDeltaPageResponse(page, 100)}},
	}
}

// notifyHarness is a synced mail view wired to a fake notifier.
func notifyHarness(t *testing.T, mode appmail.NotificationDetail) (*mailTestHarness, *ui.Tester, *fakeDesktopNotifier, *liveMode) {
	t.Helper()
	h := newMailTestHarness(t, allMailCapabilities())
	notifier := &fakeDesktopNotifier{}
	live := &liveMode{mode: mode}
	h.view.opts.Notifier = notifier
	h.view.opts.NotificationMode = live.get
	tt := newTester(t, h.renderShell, 1280, 800)
	t.Cleanup(h.view.Close)
	h.waitSynced(t, tt)
	return h, tt, notifier, live
}

func (h *mailTestHarness) refreshAndWait(t *testing.T, tt *ui.Tester) {
	t.Helper()
	h.view.Refresh()
	waitMailUntil(t, tt, func() bool { return !h.view.syncTaskActive }, "refresh to finish")
}

func TestInitialSyncShowsNoNotification(t *testing.T) {
	_, _, notifier, _ := notifyHarness(t, appmail.NotificationSenderAndSubject)
	if got := notifier.count(); got != 0 {
		t.Fatalf("initial sync notified %d times, want 0", got)
	}
}

func TestNewInboxMailNotifiesOncePrivately(t *testing.T) {
	h, tt, notifier, _ := notifyHarness(t, appmail.NotificationPrivate)
	h.queueArrival("d2", "fresh", "Grace", "SECRET-SUBJECT")
	h.refreshAndWait(t, tt)
	waitMailUntil(t, tt, func() bool { return notifier.count() == 1 }, "one notification")

	n := notifier.last()
	if n.Title != "New mail" || n.Body != "You have a new message in Inbox." || n.Count != 1 {
		t.Fatalf("notification = %q / %q count %d", n.Title, n.Body, n.Count)
	}
	if strings.Contains(n.Title+n.Body, "Grace") || strings.Contains(n.Title+n.Body, "SECRET") {
		t.Fatal("private notification leaks sender or subject")
	}
	if !notifier.hadDeadline[0] {
		t.Fatal("Notify ran without a timeout")
	}
	h.refreshAndWait(t, tt)
	if got := notifier.count(); got != 1 {
		t.Fatalf("a later sync with nothing new notified again: %d", got)
	}
}

func TestNotificationFollowsTheLiveSettingsMode(t *testing.T) {
	h, tt, notifier, live := notifyHarness(t, appmail.NotificationPrivate)

	live.set(appmail.NotificationOff)
	h.queueArrival("d2", "quiet", "Hopper", "OFF-SUBJECT")
	h.refreshAndWait(t, tt)
	time.Sleep(50 * time.Millisecond)
	if got := notifier.count(); got != 0 {
		t.Fatalf("Off mode notified %d times", got)
	}

	live.set(appmail.NotificationSenderAndSubject)
	h.queueArrival("d3", "loud", "Lovelace", "Lunch plans")
	h.refreshAndWait(t, tt)
	waitMailUntil(t, tt, func() bool { return notifier.count() == 1 }, "sender and subject notification")
	if n := notifier.last(); n.Title != "Lovelace" || n.Body != "Lunch plans" {
		t.Fatalf("notification = %q / %q, want Lovelace / Lunch plans", n.Title, n.Body)
	}
}

func TestNotificationNeverCarriesPreviewOrAddress(t *testing.T) {
	h, tt, notifier, _ := notifyHarness(t, appmail.NotificationSenderAndSubject)
	h.queueArrival("d2", "fresh", "Grace", "Hello")
	h.refreshAndWait(t, tt)
	waitMailUntil(t, tt, func() bool { return notifier.count() == 1 }, "notification")
	n := notifier.last()
	if strings.Contains(n.Title+n.Body, "example.test") {
		t.Fatalf("notification leaks an address: %q / %q", n.Title, n.Body)
	}
}

func TestMissingNotifierAndModeGetterAreSafe(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	tt := newTester(t, h.renderShell, 1280, 800)
	t.Cleanup(h.view.Close)
	h.waitSynced(t, tt)
	h.queueArrival("d2", "fresh", "Grace", "Hello")
	h.refreshAndWait(t, tt)
	if h.view.syncStatus != syncUpToDate {
		t.Fatalf("sync status = %v, want up to date", h.view.syncStatus)
	}

	// A notifier without a mode getter falls back to the private text.
	notifier := &fakeDesktopNotifier{}
	h.view.opts.Notifier = notifier
	h.queueArrival("d3", "second", "Grace", "Second")
	h.refreshAndWait(t, tt)
	waitMailUntil(t, tt, func() bool { return notifier.count() == 1 }, "fallback notification")
	if n := notifier.last(); n.Title != "New mail" || strings.Contains(n.Body, "Second") {
		t.Fatalf("fallback notification = %q / %q, want private text", n.Title, n.Body)
	}
}

func TestNotificationDeliveryFailureAndSlowDesktopDoNotAffectSync(t *testing.T) {
	h, tt, notifier, _ := notifyHarness(t, appmail.NotificationPrivate)
	notifier.err = errors.New("no session bus")
	notifier.release = make(chan struct{})
	h.queueArrival("d2", "fresh", "Grace", "Hello")
	h.view.Refresh()
	waitMailUntil(t, tt, func() bool { return h.view.syncStatus == syncUpToDate && !h.view.syncTaskActive }, "sync to finish while Notify blocks")
	close(notifier.release)
	waitMailUntil(t, tt, func() bool { return notifier.count() == 1 }, "delivery attempt")
	tt.Frame()
	if h.view.syncStatus != syncUpToDate || h.view.syncErr != nil {
		t.Fatalf("delivery failure changed sync state: %v / %v", h.view.syncStatus, h.view.syncErr)
	}
	if names := alertNames(tt); len(names) != 0 {
		t.Fatalf("delivery failure raised alerts %q", names)
	}
}

func TestPartialSyncFailureStillNotifiesCommittedInboxMail(t *testing.T) {
	h, tt, notifier, _ := notifyHarness(t, appmail.NotificationPrivate)
	// The harness lists the Inbox last; sync it first so a later folder can fail.
	slices.Reverse(h.provider.Folders)
	h.queueArrival("d2", "fresh", "Grace", "Hello")
	h.provider.Deltas[h.deletedRef] = []applicationtest.DeltaStep{{Err: appshared.ErrServiceUnavailable}}
	h.view.Refresh()
	waitMailUntil(t, tt, func() bool { return h.view.syncStatus == syncFailed && !h.view.syncTaskActive }, "failed sync")
	waitMailUntil(t, tt, func() bool { return notifier.count() == 1 }, "notification for the committed Inbox mail")
}
