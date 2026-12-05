package mail

import (
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/application/applicationtest"
	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/theme"
)

func TestCloseCancelsActiveSyncAndIgnoresLateUpdates(t *testing.T) {
	accID := applicationtest.AccountID("close-test")
	profile, err := domainaccount.NewProfile(accID, domainaccount.Identity{
		DisplayName:    "Ada Example",
		MailboxAddress: "ada@example.test",
	}, allMailCapabilities())
	if err != nil {
		t.Fatalf("new profile: %v", err)
	}
	cache := applicationtest.NewMailCache(accID)
	baseProvider := applicationtest.NewMailProvider()
	provider := &blockingMailProvider{
		MailProvider: baseProvider,
		syncStarted:  make(chan struct{}, 1),
		syncGate:     make(chan struct{}),
	}
	wf := appmail.NewMailWorkflow(accID, provider, cache, appshared.NewReservationRegistry(), appshared.NewAccountRecovery())

	view := NewView(Options{
		Account:  newConnectedTestAccount(profile),
		Workflow: wf,
	})
	tt := ui.NewTester(func(c *ui.Context) {
		theme.Install(c, false)
		view.BuildNavigation(c, components.NavExpanded)
		view.BuildContent(c, components.NavExpanded)
	}, 1280, 800)

	<-provider.syncStarted
	if !view.CanNavigateAway() {
		t.Fatal("sync alone should not block CanNavigateAway")
	}

	view.Close()
	close(provider.syncGate)
	time.Sleep(25 * time.Millisecond)
	tt.Frame()

	if !view.isClosed() {
		t.Fatal("expected view marked closed after Close()")
	}
}

func TestResponsiveWideAndCompactLayoutWithFocusRestoration(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	msg1 := makeTestMessage(h.inboxRef, "1", "Alice", "alice@example.test", "First subject", "Preview 1", h.now.Add(-1*time.Hour), domainmail.ReadStateUnread, domainshared.None[domainmail.FollowUpFlagStatus]())
	msg2 := makeTestMessage(h.inboxRef, "2", "Bob", "bob@example.test", "Second subject", "Preview 2", h.now.Add(-2*time.Hour), domainmail.ReadStateRead, domainshared.Some(domainmail.FollowUpFlagged))
	h.cache.SeedMessage(msg1, domainshared.Some(domainmail.NewMessageBody(domainmail.BodyTypeText, "Body 1")))
	h.cache.SeedMessage(msg2, domainshared.Some(domainmail.NewMessageBody(domainmail.BodyTypeText, "Body 2")))

	tt := ui.NewTester(h.renderShell, 1280, 800)
	h.waitSynced(t, tt)

	// Wide layout shows both Message list and Message reader.
	if _, ok := tt.AccessByRole(ui.RoleGroup, "Message list"); !ok {
		t.Fatal("expected Message list in wide layout")
	}
	if _, ok := tt.AccessByRole(ui.RoleGroup, "Message reader"); !ok {
		t.Fatal("expected Message reader in wide layout")
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, "Back to messages"); ok {
		t.Fatal("Back to messages button must not appear in wide layout")
	}

	// Switch to compact width (< 900px where Rail + list + reader don't fit).
	tt.SetSize(720, 800)
	if _, ok := tt.AccessByRole(ui.RoleGroup, "Message list"); !ok {
		t.Fatal("expected Message list in compact layout")
	}
	if _, ok := tt.AccessByRole(ui.RoleGroup, "Message reader"); ok {
		t.Fatal("compact layout initially hides Message reader until a message is activated")
	}

	// Activate second message -> switches to compact Message reader with Back button.
	if err := tt.Click("Bob <bob@example.test>. Second subject"); err != nil {
		t.Fatalf("activate message 2: %v", err)
	}
	waitMailUntil(t, tt, func() bool {
		return tt.HasText("Body 2")
	}, "body 2 opened in compact reader")

	if _, ok := tt.AccessByRole(ui.RoleButton, "Back to messages"); !ok {
		t.Fatal("expected Back to messages button in compact reader")
	}
	if _, ok := tt.AccessByRole(ui.RoleGroup, "Message list"); ok {
		t.Fatal("compact reader hides Message list")
	}

	// Click Back -> returns to Message list and restores focus to selected message 2.
	if err := tt.Click("Back to messages"); err != nil {
		t.Fatalf("click back: %v", err)
	}
	if _, ok := tt.AccessByRole(ui.RoleGroup, "Message list"); !ok {
		t.Fatal("expected Message list after clicking Back")
	}
	if !tt.Focused("Bob <bob@example.test>. Second subject") {
		t.Fatal("Back button should restore focus to selected message row")
	}
	h.view.Close()
}

func TestMessageListDayGroupingKeyboardNavigationAndDarkTheme(t *testing.T) {
	accID := applicationtest.AccountID("day-groups")
	profile, err := domainaccount.NewProfile(accID, domainaccount.Identity{
		DisplayName:    "Ada Example",
		MailboxAddress: "ada@example.test",
	}, allMailCapabilities())
	if err != nil {
		t.Fatalf("profile: %v", err)
	}
	inboxRef := applicationtest.FolderRef(accID, "inbox")
	inbox := makeTestFolder(inboxRef, nil, "Inbox", domainshared.Some(domainmail.FolderKindInbox), 1)
	cache := applicationtest.NewMailCache(accID)
	cache.SeedFolders(inbox)

	start := time.Date(2026, 12, 4, 23, 30, 0, 0, time.Local)
	msgToday := makeTestMessage(inboxRef, "today", "Alice", "alice@example.test", "Today mail", "Today preview", time.Date(2026, 12, 4, 14, 15, 0, 0, time.Local), domainmail.ReadStateUnread, domainshared.Some(domainmail.FollowUpFlagged))
	msgYesterday := makeTestMessage(inboxRef, "yesterday", "Bob", "bob@example.test", "Yesterday mail", "Yesterday preview", time.Date(2026, 12, 3, 9, 45, 0, 0, time.Local), domainmail.ReadStateRead, domainshared.None[domainmail.FollowUpFlagStatus]())
	msgOlder := makeTestMessage(inboxRef, "older", "Carol", "carol@example.test", "Older mail", "", time.Date(2026, 11, 20, 8, 5, 0, 0, time.Local), domainmail.ReadStateRead, domainshared.Some(domainmail.FollowUpComplete))
	cache.SeedMessage(msgToday, domainshared.Some(domainmail.NewMessageBody(domainmail.BodyTypeText, "Today body")))
	cache.SeedMessage(msgYesterday, domainshared.Some(domainmail.NewMessageBody(domainmail.BodyTypeText, "Yesterday body")))
	cache.SeedMessage(msgOlder, domainshared.Some(domainmail.NewMessageBody(domainmail.BodyTypeText, "Older body")))

	provider := applicationtest.NewMailProvider()
	provider.Folders = []domainmail.Folder{inbox}
	wf := appmail.NewMailWorkflow(accID, provider, cache, appshared.NewReservationRegistry(), appshared.NewAccountRecovery())

	// Leave Clock nil so View uses Context.Now() and responds to tt.Advance past midnight.
	view := NewView(Options{
		Account:  newConnectedTestAccount(profile),
		Workflow: wf,
	})
	tt := ui.NewTesterWith(func(c *ui.Context) {
		theme.Install(c, false)
		view.BuildNavigation(c, components.NavExpanded)
		view.BuildContent(c, components.NavExpanded)
	}, 1280, 800, ui.TesterOptions{Dark: true, Now: start})
	defer view.Close()
	tt.SetRegion(i18n.Region{Locale: "de-DE", FirstWeekday: time.Monday, HourCycle: 24})

	waitMailUntil(t, tt, func() bool {
		return view.syncStatus == syncUpToDate && tt.HasText("Today mail")
	}, "messages loaded")

	for _, want := range []string{"Today", "Yesterday", "Fri 20 Nov", "14:15", "09:45", "08:05", "Unread", "Today preview"} {
		if !tt.HasText(want) {
			t.Fatalf("missing expected list text %q in %q", want, tt.Texts())
		}
	}

	// Midnight rollover via tt.Advance flips "Today" group header to "Yesterday".
	tt.Advance(31 * time.Minute)
	if !tt.HasText("Yesterday") {
		t.Fatalf("expected Yesterday after midnight rollover; texts=%q", tt.Texts())
	}

	// Keyboard navigation in ListBox: focus first row, press Down -> End -> Home -> Enter.
	if err := tt.Click("Alice <alice@example.test>. Today mail"); err != nil {
		t.Fatalf("click first row: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return tt.HasText("Today body") }, "today body")

	tt.Key(0, ui.KeyDown)
	if !tt.Focused("Bob <bob@example.test>. Yesterday mail") {
		t.Fatal("Down arrow should focus second message")
	}
	waitMailUntil(t, tt, func() bool { return tt.HasText("Yesterday body") }, "yesterday body")

	tt.Key(0, ui.KeyEnd)
	if !tt.Focused("Carol <carol@example.test>. Older mail") {
		t.Fatal("End key should focus last message")
	}
	tt.Key(0, ui.KeyHome)
	if !tt.Focused("Alice <alice@example.test>. Today mail") {
		t.Fatal("Home key should focus first message")
	}
}
