package workspace

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	appaccount "einfach-mail/internal/application/account"
	appmail "einfach-mail/internal/application/mail"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	uimail "einfach-mail/internal/ui/mail"
	uisettings "einfach-mail/internal/ui/settings"
)

// syncCountingProvider counts the syncs the Mail view starts: each lists the
// folders once.
type syncCountingProvider struct {
	*previewProvider
	syncs atomic.Int32
	// gate, when set, holds each sync until it is closed.
	gate atomic.Pointer[chan struct{}]
	// denySend makes a send fail for the missing send permission. granted is
	// the account a review ends with, and reviewErr is the error it ends with
	// instead.
	denySend  atomic.Bool
	granted   atomic.Pointer[appaccount.ConnectedAccount]
	reviewErr atomic.Pointer[error]
}

func (p *syncCountingProvider) SendMail(ctx context.Context, id domainshared.AccountID, draft domainmail.Draft) error {
	if p.denySend.Load() {
		return appmail.ErrSendPermissionRequired
	}
	return p.previewProvider.SendMail(ctx, id, draft)
}

func (p *syncCountingProvider) ReauthorizeAccount(
	ctx context.Context,
	expected domainshared.AccountID,
	request appaccount.PermissionRequest,
	cancellation *appaccount.OperationCancellation,
) (appaccount.ConnectedAccount, error) {
	if err := p.reviewErr.Load(); err != nil {
		return appaccount.ConnectedAccount{}, *err
	}
	account, err := p.previewProvider.ReauthorizeAccount(ctx, expected, request, cancellation)
	if granted := p.granted.Load(); err == nil && granted != nil {
		return *granted, nil
	}
	return account, err
}

func (p *syncCountingProvider) ListFolders(ctx context.Context, id domainshared.AccountID) ([]domainmail.Folder, error) {
	p.syncs.Add(1)
	if gate := p.gate.Load(); gate != nil {
		select {
		case <-*gate:
		case <-ctx.Done():
		}
	}
	return p.previewProvider.ListFolders(ctx, id)
}

// keepPopoutHost opens windows that draw nothing and only record being closed.
type keepPopoutHost struct {
	mu      sync.Mutex
	windows []*keepPopoutWindow
}

func (h *keepPopoutHost) OpenWindow(opts uimail.PopoutWindowOptions) (uimail.PopoutWindow, uimail.HTMLRenderer, error) {
	win := &keepPopoutWindow{opts: opts}
	h.mu.Lock()
	h.windows = append(h.windows, win)
	h.mu.Unlock()
	return win, nil, nil
}

func (h *keepPopoutHost) open() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	open := 0
	for _, win := range h.windows {
		if !win.closed.Load() {
			open++
		}
	}
	return open
}

type keepPopoutWindow struct {
	opts   uimail.PopoutWindowOptions
	closed atomic.Bool
}

func (w *keepPopoutWindow) Focus() {}

func (w *keepPopoutWindow) Close() {
	if w.closed.CompareAndSwap(false, true) && w.opts.OnClosed != nil {
		w.opts.OnClosed()
	}
}

func (w *keepPopoutWindow) userClose() {
	if w.opts.OnCloseRequest == nil || w.opts.OnCloseRequest() {
		w.Close()
	}
}

// keepFixture is the workspace with the real Mail view over the offline
// preview data. Calendar and Address Book are the workspace's own placeholders,
// which close on leaving.
type keepFixture struct {
	t        *testing.T
	w        *Workspace
	tt       *ui.Tester
	provider *syncCountingProvider
	host     *keepPopoutHost
	mails    []*uimail.View
}

func newKeepFixture(t *testing.T) *keepFixture {
	t.Helper()
	account := previewAccount(PreviewFullAccess)
	now := time.Now().UTC()
	folders, messages, bodies := previewSeedMail(account.Profile.ID(), now)
	provider := &syncCountingProvider{previewProvider: &previewProvider{
		account: account, restores: true, seededAt: now, folders: folders, bodies: bodies,
	}}
	cache := newPreviewSessionCache(account.Profile.ID(), now, folders, messages, bodies)
	sessions := appaccount.NewAccountSessionFactory(provider, &previewCacheFactory{accountID: account.Profile.ID(), cache: cache})
	workflow := appaccount.NewAccountWorkflow(provider)
	if _, _, err := workflow.RestoreAccount(context.Background()); err != nil {
		t.Fatalf("restore: %v", err)
	}
	f := &keepFixture{t: t, provider: provider, host: &keepPopoutHost{}}
	f.w = NewWorkspace(Options{
		Workflow:           workflow,
		SessionFactory:     sessions,
		SettingsStore:      uisettings.NewMemoryStore(uisettings.AppearanceSettings{}),
		SkipInitialRestore: true,
		PopoutHost:         f.host,
		MailViewFactory: func(args FeatureViewArgs) FeaturePane {
			view := uimail.NewView(uimail.Options{
				Account:           args.Account,
				Workflow:          args.Session.Mail(),
				RequestPermission: args.RequestPermission,
				PostUI:            args.PostUI,
				SetUnread:         args.SetUnread,
				PopoutHost:        args.PopoutHost,
				Covered:           args.Covered,
				InitialComposeTo:  args.InitialComposeTo,
			})
			f.mails = append(f.mails, view)
			return view
		},
	})
	f.w.Account().SetConnectedAccountForPreview(account)
	f.tt = newTester(t, f.w.Build, 1400, 900)
	closeSettingsToMail(t, f.tt)
	f.waitFor("the first sync", func() bool { return provider.syncs.Load() >= 1 && f.tt.HasText("Q4 release checklist") })
	f.settle()
	return f
}

func (f *keepFixture) waitFor(desc string, cond func() bool) {
	f.t.Helper()
	waitWorkspaceUntil(f.t, f.tt, cond, desc)
}

// settle runs frames until the posted results are in.
func (f *keepFixture) settle() {
	f.t.Helper()
	for range 20 {
		f.tt.Frame()
		time.Sleep(2 * time.Millisecond)
	}
}

func (f *keepFixture) mail() *uimail.View {
	f.t.Helper()
	if len(f.mails) == 0 {
		f.t.Fatal("no Mail view was made")
	}
	return f.mails[len(f.mails)-1]
}

func (f *keepFixture) click(label string) {
	f.t.Helper()
	if err := f.tt.Click(label); err != nil {
		f.t.Fatalf("click %q: %v", label, err)
	}
	f.tt.Frame()
}

// compose opens a new message and types into three fields.
func (f *keepFixture) compose() {
	f.t.Helper()
	f.click("New mail")
	f.click("To")
	f.tt.Type("bob@example.test")
	f.click("Subject")
	f.tt.Type("Synthetic plan")
	f.click("Message")
	f.tt.Type("Alpha beta")
	f.tt.Frame()
}

func (f *keepFixture) field(name string) string {
	f.t.Helper()
	info, ok := f.tt.AccessNamed(name)
	if !ok {
		f.t.Fatalf("no field %q", name)
	}
	return info.Value
}

func (f *keepFixture) goTo(dest Destination) {
	f.t.Helper()
	f.w.NavigateTo(dest)
	f.settle()
	if f.w.Destination() != dest {
		f.t.Fatalf("destination = %v, want %v", f.w.Destination(), dest)
	}
}

func TestMailKeepsTheMessageWhileCalendarOrAddressBookShows(t *testing.T) {
	for _, dest := range []Destination{DestinationCalendar, DestinationAddressBook} {
		t.Run(dest.String(), func(t *testing.T) {
			f := newKeepFixture(t)
			f.compose()
			mail := f.mail()
			if !mail.HasUnsavedComposer() {
				t.Fatal("the typed message is not unsaved")
			}

			f.goTo(dest)
			if f.tt.HasText("Synthetic plan") || f.tt.HasText("Q4 release checklist") {
				t.Errorf("Mail is still drawn while %v shows: %q", dest, f.tt.Texts())
			}
			f.goTo(DestinationMail)

			if len(f.mails) != 1 || f.mail() != mail {
				t.Fatalf("Mail was made again: %d views", len(f.mails))
			}
			if !f.tt.Focused("Message") {
				t.Error("the focus did not go back to the field that had it")
			}
			if !mail.HasUnsavedComposer() {
				t.Error("the message is not there after the return")
			}
			if got := f.field("Message"); got != "Alpha beta" {
				t.Errorf("the body is %q after the return", got)
			}
			f.tt.Key(ui.Cmd, ui.KeyZ)
			f.tt.Frame()
			if got := f.field("Message"); got == "Alpha beta" {
				t.Error("undo did nothing after the return")
			}
		})
	}
}

const readerBodyLine = "Desktop accessibility pass  |  In review"

func TestWithNoMessageBeingWrittenMailComesBackWithItsFolderAndMessage(t *testing.T) {
	f := newKeepFixture(t)
	f.click("Q4 release checklist")
	f.waitFor("the message", func() bool { return f.tt.HasText(readerBodyLine) })
	mail := f.mail()
	if mail.HasUnsavedComposer() {
		t.Fatal("nothing was written")
	}

	f.goTo(DestinationCalendar)
	f.goTo(DestinationMail)

	if f.mail() != mail || mail.FolderTitle() != "Inbox" {
		t.Errorf("the view was made again, or the folder is %q", mail.FolderTitle())
	}
	f.waitFor("the message again", func() bool { return f.tt.HasText(readerBodyLine) })
}

func TestTheFocusGoesBackToTheFieldThatHadIt(t *testing.T) {
	for _, field := range []string{"To", "Subject", "Message"} {
		t.Run(field, func(t *testing.T) {
			f := newKeepFixture(t)
			f.compose()
			f.click(field)
			if !f.tt.Focused(field) {
				t.Fatalf("%s did not take the click", field)
			}
			f.goTo(DestinationCalendar)
			f.goTo(DestinationMail)
			if !f.tt.Focused(field) {
				t.Errorf("the focus is not in %s after the return", field)
			}
			// The request ends with the first build: a later one asks nothing.
			f.click("Message")
			f.goTo(DestinationAddressBook)
			f.goTo(DestinationMail)
			if !f.tt.Focused("Message") {
				t.Error("the focus is not in the field of the second visit")
			}
		})
	}
}

func TestTheMessageDoesNotTakeTheKeyboardBackWhenItDidNotHaveIt(t *testing.T) {
	f := newKeepFixture(t)
	f.compose()
	f.click("Search messages")
	if !f.tt.Focused("Search messages") {
		t.Fatal("the search field did not take the click")
	}

	f.goTo(DestinationCalendar)
	f.goTo(DestinationMail)

	for _, field := range []string{"To", "Subject", "Message"} {
		if f.tt.Focused(field) {
			t.Errorf("%s took the keyboard though the search field had it", field)
		}
	}
	// What is typed goes nowhere in the message.
	f.tt.Type("plan")
	if f.field("Message") != "Alpha beta" || f.field("Subject") != "Synthetic plan" {
		t.Errorf("the typing went into the message: %q %q", f.field("Subject"), f.field("Message"))
	}
}

func TestHiddenMailDrawsNothingAndStartsNoSync(t *testing.T) {
	f := newKeepFixture(t)
	f.compose()
	before := f.provider.syncs.Load()

	f.goTo(DestinationCalendar)
	for range 30 {
		f.tt.Frame()
		time.Sleep(time.Millisecond)
	}
	if f.tt.FrameRequested() || f.tt.Timers() != 0 {
		t.Errorf("a hidden Mail asks for frames or runs a timer: %v, %d", f.tt.FrameRequested(), f.tt.Timers())
	}
	if got := f.provider.syncs.Load(); got != before {
		t.Errorf("%d syncs started while Mail was hidden", got-before)
	}

	f.goTo(DestinationMail)
	f.waitFor("the sync of the return", func() bool { return f.provider.syncs.Load() == before+1 })
	f.settle()
	if got := f.provider.syncs.Load(); got != before+1 {
		t.Errorf("%d syncs started on the return, want 1", got-before)
	}
}

func TestSwitchingStaysInstant(t *testing.T) {
	f := newKeepFixture(t)
	f.compose()
	for _, dest := range []Destination{DestinationCalendar, DestinationMail, DestinationAddressBook, DestinationMail} {
		f.w.NavigateTo(dest)
		f.tt.Frame()
		if f.w.Destination() != dest || !f.tt.HasText(dest.String()) {
			t.Fatalf("one frame after the switch to %v it is not there: %q", dest, f.tt.Texts())
		}
		settleWindow(t, f.tt)
	}
}

func TestQuickSwitchingBackAndForthEndsWhereTheUserIs(t *testing.T) {
	f := newKeepFixture(t)
	f.compose()
	mail := f.mail()
	before := f.provider.syncs.Load()
	gate := make(chan struct{})
	f.provider.gate.Store(&gate)

	// Every switch lands before a frame: the first return starts a sync that
	// the next switches leave running.
	for range 4 {
		f.w.NavigateTo(DestinationCalendar)
		f.w.NavigateTo(DestinationMail)
		f.w.NavigateTo(DestinationAddressBook)
		f.w.NavigateTo(DestinationMail)
	}
	f.w.NavigateTo(DestinationCalendar)
	f.settle()
	f.w.NavigateTo(DestinationMail)
	f.waitFor("the sync to start", func() bool { return f.provider.syncs.Load() > before })
	f.w.NavigateTo(DestinationCalendar)
	f.w.NavigateTo(DestinationMail)
	close(gate)
	f.provider.gate.Store(nil)
	f.settle()
	f.waitFor("the sync to end", func() bool { return f.tt.HasText("Q4 release checklist") })
	f.settle()

	if f.w.Destination() != DestinationMail || f.mail() != mail || len(f.mails) != 1 {
		t.Fatalf("destination %v, views %d", f.w.Destination(), len(f.mails))
	}
	if got := f.provider.syncs.Load() - before; got != 1 {
		t.Errorf("%d syncs started across the switches, want the one that was running", got)
	}
	if !mail.HasUnsavedComposer() || f.field("Subject") != "Synthetic plan" || !f.tt.Focused("Message") {
		t.Errorf("the message or its focus is lost: subject %q", f.field("Subject"))
	}
	settleWindow(t, f.tt)
}

// brightness is the mean of the red, green and blue of the window's pixels.
func (f *keepFixture) brightness() float64 {
	f.t.Helper()
	img := f.tt.Image()
	var sum, n float64
	for y := img.Rect.Min.Y; y < img.Rect.Max.Y; y += 4 {
		for x := img.Rect.Min.X; x < img.Rect.Max.X; x += 4 {
			c := img.RGBAAt(x, y)
			sum += float64(c.R) + float64(c.G) + float64(c.B)
			n += 3
		}
	}
	return sum / n
}

func (f *keepFixture) subjectHeight() float32 {
	f.t.Helper()
	info, ok := f.tt.AccessNamed("Subject")
	if !ok {
		f.t.Fatal("no Subject field")
	}
	return info.Bounds.H
}

func TestTheWindowThemeAndTextSizeMayChangeWhileMailIsHidden(t *testing.T) {
	f := newKeepFixture(t)
	f.compose()
	lightBrightness, normalHeight := f.brightness(), f.subjectHeight()
	f.goTo(DestinationCalendar)

	f.tt.Resize(560, 900)
	f.tt.SetDark(true)
	f.tt.SetPreferences(ui.Preferences{TextScale: 1.5})
	f.settle()
	f.goTo(DestinationMail)

	if f.field("Subject") != "Synthetic plan" || f.field("Message") != "Alpha beta" {
		t.Errorf("the message changed: %q %q", f.field("Subject"), f.field("Message"))
	}
	if dark := f.brightness(); dark >= lightBrightness-30 {
		t.Errorf("the dark theme does not show: brightness %.0f, was %.0f", dark, lightBrightness)
	}
	if got := f.subjectHeight(); got <= normalHeight {
		t.Errorf("the larger text does not show: Subject is %.1f high, was %.1f", got, normalHeight)
	}
	f.tt.Resize(1400, 900)
	f.settle()
	if !f.tt.HasText("Synthetic plan") && !f.tt.HasText("Q4 release checklist") {
		t.Errorf("Mail is not drawn after the window came back: %q", f.tt.Texts())
	}
}

func TestAddressBookNewMailShowsTheOpenMessageAndOtherwiseOpensOne(t *testing.T) {
	t.Run("a message is open", func(t *testing.T) {
		f := newKeepFixture(t)
		f.compose()
		f.goTo(DestinationAddressBook)
		f.w.ComposeTo("zed@example.test")
		f.settle()
		f.waitFor("Mail", func() bool { return f.w.Destination() == DestinationMail })
		f.settle()
		if f.field("Subject") != "Synthetic plan" || f.field("Message") != "Alpha beta" {
			t.Errorf("the open message changed: %q %q", f.field("Subject"), f.field("Message"))
		}
		if !f.tt.HasText("bob@example.test") {
			t.Errorf("the open message lost its recipient: %q", f.tt.Texts())
		}
		if f.tt.HasText("zed@example.test") {
			t.Error("the address was applied to the open message")
		}
		if !f.tt.HasText("Finish or discard the open message first.") {
			t.Errorf("nothing says why the address is not there: %q", f.tt.Texts())
		}
	})
	t.Run("none is open", func(t *testing.T) {
		f := newKeepFixture(t)
		f.goTo(DestinationAddressBook)
		f.w.ComposeTo("zed@example.test")
		f.waitFor("a message to the address", func() bool { return f.tt.Focused("Subject") })
		if !f.tt.HasText("zed@example.test") {
			t.Errorf("the new message is not addressed to the contact: %q", f.tt.Texts())
		}
		if len(f.mails) != 1 {
			t.Errorf("%d Mail views, want the kept one", len(f.mails))
		}
	})
}

func TestACloseOfAnyKindClosesTheHiddenMailToo(t *testing.T) {
	cases := map[string]func(f *keepFixture){
		"workspace close": func(f *keepFixture) { f.w.Close() },
		"restore":         func(f *keepFixture) { f.w.onRestoreStarted() },
		"sign out":        func(f *keepFixture) { f.w.onSignOutRequested() },
	}
	for name, run := range cases {
		t.Run(name, func(t *testing.T) {
			f := newKeepFixture(t)
			f.compose()
			f.click("Pop out")
			if f.host.open() != 1 {
				t.Fatalf("%d windows are open", f.host.open())
			}
			f.goTo(DestinationCalendar)
			if f.host.open() != 1 || len(f.w.kept) == 0 {
				t.Fatalf("the window or the kept Mail is gone: %d, %d", f.host.open(), len(f.w.kept))
			}

			run(f)

			if len(f.w.kept) > 0 || f.host.open() != 0 {
				t.Errorf("kept %v, windows open %d", len(f.w.kept) > 0, f.host.open())
			}
		})
	}
}

func TestACompositionWindowStaysOpenWhileCalendarShows(t *testing.T) {
	f := newKeepFixture(t)
	f.compose()
	f.click("Pop out")
	f.goTo(DestinationCalendar)
	f.goTo(DestinationAddressBook)
	f.goTo(DestinationMail)
	if f.host.open() != 1 {
		t.Errorf("%d windows are open after the switches, want 1", f.host.open())
	}
	if !f.mail().HasUnsavedComposer() {
		t.Error("the message is lost")
	}
}

func TestSignOutNamesTheUnsavedMessageWhileCalendarShows(t *testing.T) {
	for _, where := range []string{"inline", "compose window", "docked while hidden"} {
		t.Run(where, func(t *testing.T) {
			f := newKeepFixture(t)
			f.compose()
			if where != "inline" {
				f.click("Pop out")
			}
			f.goTo(DestinationCalendar)
			if where == "docked while hidden" {
				f.host.windows[0].userClose()
			}
			f.w.NavigateTo(DestinationSettings)
			f.tt.Frame()
			if err := f.tt.Click("Sign out"); err != nil {
				t.Fatalf("click Sign out: %v", err)
			}
			waitWorkspaceUntil(t, f.tt, func() bool { return f.tt.HasText(removalBodyText) }, "sign-out confirmation")
			if !f.tt.HasText(unsavedNoticeText) {
				t.Errorf("the confirmation does not name the message: %q", f.tt.Texts())
			}
		})
	}
}

func TestClosingTheComposeWindowLeavesTheCurrentDestinationInPlace(t *testing.T) {
	for _, dest := range []Destination{DestinationCalendar, DestinationAddressBook, DestinationSettings} {
		t.Run(dest.String(), func(t *testing.T) {
			f := newKeepFixture(t)
			f.compose()
			f.click("Pop out")
			f.goTo(dest)
			f.host.windows[0].userClose()
			f.waitFor("the Open Mail action", func() bool { return f.tt.HasText("Your message is back in Mail.") })
			if f.w.Destination() != dest || f.host.open() != 0 || !f.w.hasUnsavedInput() {
				t.Fatal("caption Close switched destinations, left a window open or lost the message")
			}
			f.click("Open Mail")
			if f.w.Destination() != DestinationMail || f.field("Message") != "Alpha beta" || f.field("Subject") != "Synthetic plan" {
				t.Fatal("Open Mail did not return to the message")
			}
		})
	}
}

func TestDockedComposerToastDismissesOnReturnToMailOrSignOut(t *testing.T) {
	const dockedMsg = "Your message is back in Mail."
	cases := []struct {
		name      string
		away      []Destination
		act       func(f *keepFixture)
		wantDest  Destination
		wantToast bool
	}{
		{
			name:     "manual goTo Mail",
			away:     []Destination{DestinationCalendar},
			act:      func(f *keepFixture) { f.goTo(DestinationMail) },
			wantDest: DestinationMail,
		},
		{
			name:     "CloseSettings over Mail",
			away:     []Destination{DestinationSettings},
			act:      func(f *keepFixture) { f.w.CloseSettings() },
			wantDest: DestinationMail,
		},
		{
			name:      "CloseSettings over Calendar keeps toast",
			away:      []Destination{DestinationCalendar, DestinationSettings},
			act:       func(f *keepFixture) { f.w.CloseSettings() },
			wantDest:  DestinationCalendar,
			wantToast: true,
		},
		{
			name:     "sign out",
			away:     []Destination{DestinationSettings},
			act:      func(f *keepFixture) { f.w.onSignOutRequested() },
			wantDest: DestinationSettings,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newKeepFixture(t)
			f.compose()
			f.click("Pop out")
			for _, dest := range tc.away {
				f.goTo(dest)
			}
			f.host.windows[0].userClose()
			f.waitFor("the docked toast", func() bool { return f.tt.HasText(dockedMsg) })

			tc.act(f)
			f.settle()
			f.tt.Advance(500 * time.Millisecond)
			f.tt.Frame()
			if f.w.Destination() != tc.wantDest {
				t.Errorf("destination = %v, want %v", f.w.Destination(), tc.wantDest)
			}
			if got := f.tt.HasText(dockedMsg); got != tc.wantToast {
				t.Errorf("docked toast visible = %v, want %v; texts=%q", got, tc.wantToast, f.tt.Texts())
			}
		})
	}
}
