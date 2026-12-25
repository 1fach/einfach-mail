package account

import (
	"image"
	"math"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	appaccount "einfach-mail/internal/application/account"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	"einfach-mail/internal/ui/theme"
)

// stateFixture shows the Accounts body in a state the test sets.
type stateFixture struct {
	tt   *ui.Tester
	view *View
	acc  appaccount.ConnectedAccount
}

func newStateFixture(t *testing.T, hooks Hooks, set func(v *View, acc appaccount.ConnectedAccount)) *stateFixture {
	t.Helper()
	acc := syntheticAccount(appaccount.ProviderMicrosoftGraph, domainaccount.FullAccessCapabilities())
	id := acc.Profile.ID()
	view := NewView(Options{
		SkipInitialRestore: true,
		Services: Services{
			Workflow:       appaccount.NewAccountWorkflow(&fakeProvider{savedID: &id}),
			SessionFactory: &fakeRemover{},
		},
		Hooks: hooks,
	})
	tt := newTester(t, renderAccount(view), 1000, 800)
	view.commit(func() { set(view, acc) })
	tt.Frame()
	return &stateFixture{tt: tt, view: view, acc: acc}
}

// within fails unless the text is drawn inside the group with the given name.
func (f *stateFixture) within(t *testing.T, group, text string) {
	t.Helper()
	card, ok := f.tt.AccessByRole(ui.RoleGroup, group)
	if !ok {
		t.Fatalf("no %q card; texts %q", group, f.tt.Texts())
	}
	at, ok := f.tt.Find(text)
	if !ok {
		t.Fatalf("no %q on the page; texts %q", text, f.tt.Texts())
	}
	b := card.Bounds
	if at.X < b.X || at.Y < b.Y || at.X+at.W > b.X+b.W || at.Y+at.H > b.Y+b.H {
		t.Errorf("%q is drawn at %+v, outside the %q card %+v", text, at, group, b)
	}
}

func (f *stateFixture) missing(t *testing.T, text string) {
	t.Helper()
	if f.tt.HasText(text) {
		t.Errorf("%q is shown, want it hidden; texts %q", text, f.tt.Texts())
	}
}

func connectedState(v *View, acc appaccount.ConnectedAccount) {
	v.status = Status{Kind: StatusConnected, Account: &acc}
}

func TestEachMessageSitsInTheCardItIsAbout(t *testing.T) {
	type state struct {
		name, card, text string
		hooks            Hooks
		set              func(v *View, acc appaccount.ConnectedAccount)
		hidden           []string
	}
	for _, c := range []state{
		{
			name: "a failed Microsoft 365 sign-in", card: "Microsoft 365",
			text: OperationErrorMessage(appaccount.ErrSignInFailed),
			set: func(v *View, _ appaccount.ConnectedAccount) {
				v.status = Status{Kind: StatusFailed, Error: appaccount.ErrSignInFailed, Provider: appaccount.ProviderMicrosoftGraph}
			},
			hidden: []string{"Connecting to account…"},
		},
		{
			name: "a saved sign-in that expired", card: "Saved sign-in",
			text: OperationErrorMessage(appaccount.ErrSignInExpired),
			set: func(v *View, _ appaccount.ConnectedAccount) {
				v.status = Status{Kind: StatusFailed, Error: appaccount.ErrSignInExpired, SavedCredentialState: CredentialMayExist}
			},
		},
		{
			name: "a sign-out that left the saved sign-in", card: "Ada Example",
			text: OperationErrorMessage(appshared.ErrCredentialStoreUnavailable),
			set: func(v *View, acc appaccount.ConnectedAccount) {
				v.status = Status{Kind: StatusSignOutFailed, Account: &acc, Error: appshared.ErrCredentialStoreUnavailable}
			},
		},
		{
			name: "a sign-out that an unresolved send blocks", card: "Ada Example",
			text: CacheRemovalErrorMessage(appaccount.ErrPendingMailSend),
			set: func(v *View, acc appaccount.ConnectedAccount) {
				connectedState(v, acc)
				v.cacheRemovalError = appaccount.ErrPendingMailSend
			},
		},
		{
			name: "a missing cache key", card: "Ada Example",
			text:  CacheOpenErrorMessage(appshared.ErrCacheMissingEncryptionKey),
			hooks: Hooks{CacheOpenError: func() error { return appshared.ErrCacheMissingEncryptionKey }},
			set:   connectedState,
		},
		{
			name: "the cache that opens", card: "Ada Example",
			text:  "Opening account…",
			hooks: Hooks{OpeningLabel: func() string { return "Opening account…" }},
			set:   connectedState,
		},
		{
			name: "a sign-out that runs", card: "Ada Example",
			text: "Removing saved sign-in…",
			set: func(v *View, acc appaccount.ConnectedAccount) {
				v.status = Status{Kind: StatusSigningOut, Account: &acc}
			},
		},
		{
			name: "a saved sign-in that is removed", card: "Removing saved sign-in…",
			text: "Removing saved sign-in…",
			set:  func(v *View, _ appaccount.ConnectedAccount) { v.status = Status{Kind: StatusSigningOut} },
		},
		{
			name: "a permission review that failed", card: "Permissions",
			text: ReauthorizationErrorMessage(appaccount.ErrSignInCancelled),
			set: func(v *View, acc appaccount.ConnectedAccount) {
				request := appaccount.PermissionCurrent
				v.status = Status{Kind: StatusReauthorizationFailed, Account: &acc, Error: appaccount.ErrSignInCancelled}
				v.pendingPermissionReview = &request
			},
		},
		{
			name: "a permission review that waits for the browser", card: "Permissions",
			text: "Waiting for Microsoft in your browser…",
			set: func(v *View, acc appaccount.ConnectedAccount) {
				v.status = Status{Kind: StatusReauthorizing, Account: &acc, Cancellation: appaccount.NewOperationCancellation()}
			},
		},
		{
			name: "a sign-in that waits for the browser", card: "Microsoft 365",
			text: "Connecting to account…",
			set: func(v *View, _ appaccount.ConnectedAccount) {
				v.status = Status{
					Kind: StatusConnecting, Provider: appaccount.ProviderMicrosoftGraph,
					Cancellation: appaccount.NewOperationCancellation(),
				}
			},
		},
		{
			name: "a Microsoft 365 setup that is missing", card: "Microsoft 365",
			text: SetupIssueMissingClientID.Message(),
			set: func(v *View, _ appaccount.ConnectedAccount) {
				v.services.Microsoft365SetupIssue = SetupIssueMissingClientID
			},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newStateFixture(t, c.hooks, c.set)
			f.within(t, c.card, c.text)
			if n := countText(f.tt, c.text); n != 1 {
				t.Errorf("%q is said %d times, want once; texts %q", c.text, n, f.tt.Texts())
			}
		})
	}
}

func countText(tt *ui.Tester, text string) int {
	n := 0
	for _, shown := range tt.Texts() {
		if shown == text {
			n++
		}
	}
	return n
}

func TestNoBannerSitsAboveTheCards(t *testing.T) {
	f := newStateFixture(t, Hooks{}, func(v *View, acc appaccount.ConnectedAccount) {
		v.status = Status{Kind: StatusFailed, Error: appaccount.ErrSignInFailed, Provider: appaccount.ProviderMicrosoftGraph}
	})
	card, ok := f.tt.AccessByRole(ui.RoleGroup, "Microsoft 365")
	if !ok {
		t.Fatal("no Microsoft 365 card")
	}
	if alert, ok := f.tt.AccessByRole(ui.RoleAlert, OperationErrorMessage(appaccount.ErrSignInFailed)); !ok ||
		alert.Bounds.Y < card.Bounds.Y {
		t.Errorf("the error is not an alert inside the card: %+v ok=%v card=%+v", alert.Bounds, ok, card.Bounds)
	}
}

func TestAConnectingSignInHidesTheOtherProviderAndOffersCancelOnItsCard(t *testing.T) {
	f := newStateFixture(t, Hooks{}, func(v *View, _ appaccount.ConnectedAccount) {
		v.status = Status{
			Kind: StatusConnecting, Provider: appaccount.ProviderExchangeEws,
			Cancellation: appaccount.NewOperationCancellation(),
		}
	})
	f.within(t, "Exchange Server", "Cancel")
	f.missing(t, "Microsoft 365")
	if _, ok := f.tt.AccessByRole(ui.RoleButton, "Cancel sign-in"); !ok {
		t.Error("the Cancel button has no accessible name that holds its text")
	}
}

func TestFinishingASignInLeavesNothingToPress(t *testing.T) {
	f := newStateFixture(t, Hooks{}, func(v *View, _ appaccount.ConnectedAccount) {
		v.status = Status{Kind: StatusCancellingConnect, Provider: appaccount.ProviderMicrosoftGraph}
	})
	f.within(t, "Microsoft 365", "Finishing sign-in…")
	f.missing(t, "Cancel")
}

func TestWhileAReviewRunsReviewAndSignOutAreGoneAndCancelIsInThePermissionsCard(t *testing.T) {
	f := newStateFixture(t, Hooks{}, func(v *View, acc appaccount.ConnectedAccount) {
		v.status = Status{Kind: StatusReauthorizing, Account: &acc, Cancellation: appaccount.NewOperationCancellation()}
	})
	f.within(t, "Permissions", "Cancel")
	f.missing(t, "Review")
	f.missing(t, "Sign out")
}

func TestAFailedReviewKeepsItsWayOutInTheCard(t *testing.T) {
	f := newStateFixture(t, Hooks{}, func(v *View, acc appaccount.ConnectedAccount) {
		request := appaccount.PermissionCurrent
		v.status = Status{Kind: StatusReauthorizationFailed, Account: &acc, Error: appaccount.ErrSignInCancelled}
		v.pendingPermissionReview = &request
	})
	f.within(t, "Permissions", "Continue to Microsoft")
	f.within(t, "Permissions", "Cancel")
	f.missing(t, "Sign out")
}

func TestASignInThatFailedInTheExchangeFormIsSaidInTheForm(t *testing.T) {
	f := newStateFixture(t, Hooks{}, func(v *View, _ appaccount.ConnectedAccount) {
		v.status = Status{Kind: StatusDisconnected}
		v.OpenEwsForm()
		v.status = Status{Kind: StatusFailed, Error: appshared.ErrAccessDenied, Provider: appaccount.ProviderExchangeEws}
	})
	message := OperationErrorMessage(appshared.ErrAccessDenied)
	f.within(t, "Exchange Server", message)
	form, _ := f.tt.Find(message)
	submit, ok := f.tt.AccessByRole(ui.RoleButton, "Connect")
	if !ok || form.Y > submit.Bounds.Y {
		t.Errorf("the message is not above the buttons: message %+v, Connect %+v", form, submit.Bounds)
	}
	// Cancel closes the form, and the refusal goes with it instead of landing
	// on a card it is not about.
	if err := f.tt.Click("Cancel"); err != nil {
		t.Fatalf("click Cancel: %v", err)
	}
	f.tt.Frame()
	f.missing(t, message)
	if f.view.Status().Kind != StatusDisconnected {
		t.Errorf("status after cancelling the form = %v, want disconnected", f.view.Status().Kind)
	}
}

func TestErrorsAreAnnouncedAsAlertsAndWorkAsStatus(t *testing.T) {
	f := newStateFixture(t, Hooks{}, func(v *View, _ appaccount.ConnectedAccount) {
		v.status = Status{Kind: StatusDisconnected}
	})
	f.tt.UseScreenReader()
	f.view.commit(func() {
		v := f.view
		v.status = Status{Kind: StatusFailed, Error: appaccount.ErrSignInFailed, Provider: appaccount.ProviderMicrosoftGraph}
	})
	f.tt.Frame()
	message := OperationErrorMessage(appaccount.ErrSignInFailed)
	found := false
	for _, alert := range f.tt.Alerts() {
		found = found || alert == message
	}
	if !found {
		t.Errorf("the error was not read out at once")
	}
	f.view.commit(func() {
		f.view.status = Status{
			Kind: StatusConnecting, Provider: appaccount.ProviderMicrosoftGraph,
			Cancellation: appaccount.NewOperationCancellation(),
		}
	})
	f.tt.Frame()
	if _, ok := f.tt.AccessByRole(ui.RoleStatus, "Connecting to account…"); !ok {
		t.Errorf("progress is not a status a screen reader follows")
	}
}

func TestAMicrosoft365FailureStaysOnItsCardWhenTheExchangeFormOpens(t *testing.T) {
	f := newStateFixture(t, Hooks{}, func(v *View, _ appaccount.ConnectedAccount) {
		v.status = Status{Kind: StatusFailed, Error: appaccount.ErrSignInFailed, Provider: appaccount.ProviderMicrosoftGraph}
	})
	message := OperationErrorMessage(appaccount.ErrSignInFailed)
	if err := f.tt.Click("Connect Exchange Server…"); err != nil {
		t.Fatalf("open the form: %v", err)
	}
	f.tt.Frame()
	f.within(t, "Microsoft 365", message)
	if n := countText(f.tt, message); n != 1 {
		t.Errorf("the Microsoft 365 failure is said %d times, want once", n)
	}
}

func TestTheConfirmationKeepsTheFocusInsideItAndIsNamedByItsQuestion(t *testing.T) {
	f := newRemovalFixture(t, Hooks{})
	f.open(t)
	allowed := map[string]bool{"Cancel": true, "Sign out": true}
	for range 6 {
		f.tt.Key(0, ui.KeyTab)
		f.tt.Frame()
		ok := false
		for name := range allowed {
			ok = ok || f.tt.Focused(name)
		}
		if !ok {
			t.Fatalf("Tab left the dialog; texts %q", f.tt.Texts())
		}
	}
}

func TestEveryStateFitsABigTextSizeInASmallWindow(t *testing.T) {
	for _, scale := range []float32{1.5} {
		for name, set := range map[string]func(v *View, acc appaccount.ConnectedAccount){
			"blocked": func(v *View, acc appaccount.ConnectedAccount) {
				connectedState(v, acc)
				v.cacheRemovalError = appaccount.ErrPendingMailSend
			},
			"expired": func(v *View, _ appaccount.ConnectedAccount) {
				v.status = Status{Kind: StatusFailed, Error: appaccount.ErrSignInExpired, SavedCredentialState: CredentialMayExist}
			},
			"waiting": func(v *View, acc appaccount.ConnectedAccount) {
				v.status = Status{Kind: StatusReauthorizing, Account: &acc, Cancellation: appaccount.NewOperationCancellation()}
			},
			"connecting": func(v *View, _ appaccount.ConnectedAccount) {
				v.status = Status{Kind: StatusConnecting, Provider: appaccount.ProviderMicrosoftGraph, Cancellation: appaccount.NewOperationCancellation()}
			},
		} {
			t.Run(name, func(t *testing.T) {
				acc := syntheticAccount(appaccount.ProviderMicrosoftGraph, domainaccount.FullAccessCapabilities())
				id := acc.Profile.ID()
				view := NewView(Options{
					SkipInitialRestore: true,
					Services:           Services{Workflow: appaccount.NewAccountWorkflow(&fakeProvider{savedID: &id}), SessionFactory: &fakeRemover{}},
				})
				tt := newTester(t, renderAccount(view), 420, 700, ui.TesterOptions{Preferences: ui.Preferences{TextScale: scale}})
				view.commit(func() { set(view, acc) })
				tt.Frame()
				for _, info := range tt.AccessAll() {
					if info.Role != ui.RoleButton && info.Role != ui.RoleAlert && info.Role != ui.RoleStatus {
						continue
					}
					if b := info.Bounds; b.W > 0 && (b.X < 0 || b.X+b.W > 420) {
						t.Errorf("%q leaves the 420 px window at %vx: %+v", info.Name, scale, b)
					}
				}
			})
		}
	}
}

func TestStatusTextAndTheRedActionKeepFourAndAHalfToOne(t *testing.T) {
	for _, dark := range []bool{false, true} {
		p := theme.For(dark)
		surfaces := map[string]s.Color{"card": p.Card, "glass pill": p.Glass.Pill.Over(p.Content)}
		for name, surface := range surfaces {
			if got := theme.ContrastRatio(p.Text, surface); got < 4.5 {
				t.Errorf("dark=%v: status text on the %s is %.2f:1", dark, name, got)
			}
			if got := theme.ContrastRatio(p.Danger.Base, surface); got < 4.5 {
				t.Errorf("dark=%v: Remove saved sign-in on the %s is %.2f:1", dark, name, got)
			}
		}
	}
}

func TestAnExpiredOrRejectedSavedSignInSaysToRemoveItBecauseConnectingIsBlockedUntilThen(t *testing.T) {
	for err, want := range map[error]string{
		appaccount.ErrSignInExpired:       "The saved sign-in has expired. Remove it, then sign in again.",
		appaccount.ErrAccessTokenRejected: "The server rejected the saved sign-in. Remove it, then sign in again.",
	} {
		if got := OperationErrorMessage(err); got != want {
			t.Errorf("OperationErrorMessage(%v) = %q, want %q", err, got, want)
		}
	}
}

func TestCancellingAnExchangeSignInStaysOnTheExchangeCard(t *testing.T) {
	f := newStateFixture(t, Hooks{}, func(v *View, _ appaccount.ConnectedAccount) {
		v.status = Status{
			Kind: StatusConnecting, Provider: appaccount.ProviderExchangeEws,
			Cancellation: appaccount.NewOperationCancellation(),
		}
	})
	f.view.CancelConnect()
	f.tt.Frame()
	f.within(t, "Exchange Server", "Finishing sign-in…")
	f.missing(t, "Microsoft 365")
}

func TestThePermissionsTitleIsMediumWhereTheOtherCardTitlesAreSemibold(t *testing.T) {
	f := newStateFixture(t, Hooks{}, func(v *View, acc appaccount.ConnectedAccount) { connectedState(v, acc) })
	card, ok := f.tt.AccessByRole(ui.RoleGroup, "Permissions")
	if !ok {
		t.Fatalf("no Permissions card; texts %q", f.tt.Texts())
	}
	// The title is the first text after the shield tile, in the middle of the row.
	title := ui.Rect{X: card.Bounds.X + 56, Y: card.Bounds.Y + (card.Bounds.H-17)/2, W: 100, H: 17}
	inkOf := func(tt *ui.Tester, at ui.Rect) float64 {
		img := tt.Image()
		area := image.Rect(int(at.X), int(at.Y), int(at.X+at.W), int(at.Y+at.H))
		ground := img.RGBAAt(area.Min.X, area.Min.Y)
		var ink float64
		for y := area.Min.Y; y < area.Max.Y; y++ {
			for x := area.Min.X; x < area.Max.X; x++ {
				got := img.RGBAAt(x, y)
				diff := math.Abs(float64(got.R)-float64(ground.R)) + math.Abs(float64(got.G)-float64(ground.G)) + math.Abs(float64(got.B)-float64(ground.B))
				if diff > 240 {
					ink += diff
				}
			}
		}
		return ink
	}
	probeInk := func(weight s.Weight) float64 {
		probe := newTester(t, func() { installTheme(); ui.Text("Permissions").Style(s.FontWeight(weight)) }, 300, 60)
		probe.Frame()
		return inkOf(probe, ui.Rect{W: 100, H: 17})
	}
	got, medium, semibold := inkOf(f.tt, title), probeInk(s.Medium), probeInk(s.Semibold)
	if math.Abs(got-medium) >= math.Abs(got-semibold) {
		t.Errorf("the title has ink %.0f, closer to semibold %.0f than to medium %.0f", got, semibold, medium)
	}
}

func TestTheServerUrlLinesUpWithTheOtherFieldsAndItsHelpIsOneShortLine(t *testing.T) {
	_, tt := openEwsForm(t, &fakeProvider{})
	if err := tt.Click("Advanced"); err != nil {
		t.Fatal(err)
	}
	settleAdvanced(tt)
	mailServer, ok1 := tt.AccessByRole(ui.RoleTextField, "Mail server (optional)")
	serverURL, ok2 := tt.AccessByRole(ui.RoleTextField, "Server URL (optional)")
	if !ok1 || !ok2 {
		t.Fatalf("missing fields; %+v", tt.AccessAll())
	}
	if math.Abs(float64(mailServer.Bounds.X-serverURL.Bounds.X)) > 1 || math.Abs(float64(mailServer.Bounds.W-serverURL.Bounds.W)) > 1 {
		t.Errorf("Server URL %+v is not flush with Mail server %+v", serverURL.Bounds, mailServer.Bounds)
	}
	if !tt.HasText("Only needed if your server can't be found automatically.") {
		t.Errorf("the help text is not the short one; texts %q", tt.Texts())
	}
}

func TestNewerCacheErrorMessages(t *testing.T) {
	t.Parallel()
	const want = "A newer version of Einfach Mail updated the local cache. Update the app to use it."
	if got := CacheOpenErrorMessage(appshared.ErrCacheNewerSchema); got != want {
		t.Errorf("CacheOpenErrorMessage = %q, want %q", got, want)
	}
	if got := CacheRemovalErrorMessage(appshared.ErrCacheNewerSchema); got != want {
		t.Errorf("CacheRemovalErrorMessage = %q, want %q", got, want)
	}
}
