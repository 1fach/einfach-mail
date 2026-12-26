package workspace

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/ui"

	appaccount "einfach-mail/internal/application/account"
	domainaccount "einfach-mail/internal/domain/account"
	domainshared "einfach-mail/internal/domain/shared"
	uiaccount "einfach-mail/internal/ui/account"
	"einfach-mail/internal/ui/components"
)

// heldPane is a hideable pane that keeps a cache handle of its own while it
// lives, as a pane with work running on the session does. The cache refuses to
// remove an account that a handle other than the session's still holds, so
// only a pane that closed before the removal lets it through.
type heldPane struct {
	*testFeaturePane
	lease        appaccount.SessionCache
	hides, shows int
	composeTo    string
	// unsaved is a message the pane holds, as the test sets it. It sits in a
	// plain field, as in the Mail pane, so only Follow tells a binding.
	unsaved bool
	// keeps is whether the pane's recovery holds the unsaved message.
	keeps bool
	rev   components.Revision
	// forgotten counts the calls that removed the message the pane keeps.
	forgotten atomic.Int32
}

func (p *heldPane) Follow()                    { p.rev.Follow() }
func (p *heldPane) HasUnsavedComposer() bool   { return p.unsaved }
func (p *heldPane) KeepsUnsavedComposer() bool { return p.keeps }
func (p *heldPane) ForgetComposerRecovery()    { p.forgotten.Add(1) }

func (p *heldPane) setUnsaved(unsaved bool) {
	p.unsaved = unsaved
	p.rev.Bump()
}

func (p *heldPane) Hide()                 { p.hides++ }
func (p *heldPane) Show(composeTo string) { p.shows++; p.composeTo = composeTo }
func (p *heldPane) Close()                { p.testFeaturePane.Close(); _ = p.lease.Close() }

type heldFixture struct {
	w      *Workspace
	tt     *ui.Tester
	caches *leaseCacheFactory
	panes  []*heldPane
}

// newHeldFixture leaves Mail hidden under Calendar.
func newHeldFixture(t *testing.T) *heldFixture {
	t.Helper()
	w, _, caches, _ := newLeaseWorkspace(t)
	f := &heldFixture{w: w, caches: caches}
	w.mailFactory = func(args FeatureViewArgs) FeaturePane {
		lease, err := caches.OpenForAccount(context.Background(), args.Account.Profile.ID())
		if err != nil {
			t.Fatalf("open the pane's handle: %v", err)
		}
		pane := &heldPane{testFeaturePane: &testFeaturePane{name: "Mail", args: args}, lease: lease}
		f.panes = append(f.panes, pane)
		return pane
	}
	f.tt = newTester(t, w.Build, 1280, 800)
	closeSettingsToMail(t, f.tt)
	waitWorkspaceUntil(t, f.tt, func() bool { return w.activePane != nil }, "Mail pane open")
	w.NavigateTo(DestinationCalendar)
	waitWorkspaceUntil(t, f.tt, func() bool { return w.Destination() == DestinationCalendar && len(w.kept) > 0 }, "Mail kept under Calendar")
	return f
}

func (f *heldFixture) pane() *heldPane { return f.panes[0] }

func TestSigningOutWithHiddenMailRemovesTheCacheWithNoHandleLeft(t *testing.T) {
	f := newHeldFixture(t)
	if f.pane().hides != 1 || f.pane().closed.Load() {
		t.Fatalf("hides %d, closed %v: Mail was not kept", f.pane().hides, f.pane().closed.Load())
	}
	f.w.NavigateTo(DestinationSettings)
	f.tt.Frame()

	confirmSignOut(t, f.tt)
	waitWorkspaceUntil(t, f.tt, func() bool {
		return f.w.Account().Status().Kind == uiaccount.StatusDisconnected || f.w.Account().CacheRemovalError() != nil
	}, "the sign-out outcome")

	if err := f.w.Account().CacheRemovalError(); err != nil {
		t.Fatalf("the removal failed: %v", err)
	}
	if !f.pane().closed.Load() || len(f.w.kept) > 0 || f.w.Session() != nil {
		t.Errorf("a pane or the session outlived the sign-out: closed %v, kept %v", f.pane().closed.Load(), len(f.w.kept) > 0)
	}
}

func TestEveryPathThatEndsASessionClosesTheHiddenPaneFirst(t *testing.T) {
	cases := map[string]func(f *heldFixture){
		"app shutdown": func(f *heldFixture) { f.w.Close() },
		"restore":      func(f *heldFixture) { f.w.Account().StartRestore() },
		"account switch": func(f *heldFixture) {
			f.w.Account().SetConnectedAccountForPreview(otherPreviewAccount(t))
			f.w.NavigateTo(DestinationMail)
		},
	}
	for name, run := range cases {
		t.Run(name, func(t *testing.T) {
			f := newHeldFixture(t)
			pane := f.pane()
			run(f)
			waitWorkspaceUntil(t, f.tt, func() bool { return pane.closed.Load() }, "the hidden pane to close")
			if len(f.w.kept) > 0 && f.w.kept[DestinationMail].pane == HideablePane(pane) {
				t.Error("the closed pane is still kept")
			}
		})
	}
}

func TestReturningToHiddenMailShowsTheKeptPaneAndHandsItTheAddress(t *testing.T) {
	f := newHeldFixture(t)
	pane := f.pane()

	f.w.ComposeTo("zed@example.test")
	waitWorkspaceUntil(t, f.tt, func() bool { return f.w.Destination() == DestinationMail }, "Mail")
	if len(f.panes) != 1 || f.w.activePane != FeaturePane(pane) || pane.shows != 1 || pane.composeTo != "zed@example.test" {
		t.Errorf("panes %d, shows %d, address %q", len(f.panes), pane.shows, pane.composeTo)
	}
	if len(f.w.kept) > 0 || f.w.pageDest != DestinationMail {
		t.Errorf("kept %v, page %v", len(f.w.kept) > 0, f.w.pageDest)
	}
}

func TestAHiddenPaneMadeForAnotherAccountStateIsBuiltAgainUnlessItHoldsAMessage(t *testing.T) {
	for name, unsaved := range map[string]bool{"nothing is written": false, "a message is written": true} {
		t.Run(name, func(t *testing.T) {
			f := newHeldFixture(t)
			pane := f.pane()
			pane.setUnsaved(unsaved)
			// The same account, with new permissions, as after a review.
			original := f.w.kept[DestinationMail].account
			changed := original
			changed.ProviderKind = appaccount.ProviderExchangeEws
			f.w.Account().SetConnectedAccountForPreview(changed)

			f.w.NavigateTo(DestinationMail)
			waitWorkspaceUntil(t, f.tt, func() bool { return f.w.Destination() == DestinationMail && f.w.activePane != nil }, "Mail")

			if unsaved {
				if pane.closed.Load() || len(f.panes) != 1 || pane.shows != 1 || f.w.activePane != FeaturePane(pane) {
					t.Errorf("the message was dropped: closed %v, panes %d, shows %d", pane.closed.Load(), len(f.panes), pane.shows)
				}
				// The pane keeps the account it was made for, so once the message
				// is gone the next return builds it again.
				if !sameAccount(f.w.paneAccount, original) {
					t.Error("the workspace holds an account the pane was not made for")
				}
				pane.setUnsaved(false)
				f.w.NavigateTo(DestinationCalendar)
				waitWorkspaceUntil(t, f.tt, func() bool { return f.w.Destination() == DestinationCalendar && len(f.w.kept) > 0 }, "Mail kept")
				f.w.NavigateTo(DestinationMail)
				waitWorkspaceUntil(t, f.tt, func() bool { return f.w.Destination() == DestinationMail && f.w.activePane != nil }, "Mail")
				if !pane.closed.Load() || len(f.panes) != 2 {
					t.Errorf("the pane is not built again for the new account: closed %v, panes %d", pane.closed.Load(), len(f.panes))
				}
				return
			}
			if !pane.closed.Load() || len(f.panes) != 2 || pane.shows != 0 {
				t.Errorf("the stale pane was shown again: closed %v, panes %d, shows %d", pane.closed.Load(), len(f.panes), pane.shows)
			}
		})
	}
}

func TestTheSignOutNoticeFollowsTheMessageOfAHiddenPane(t *testing.T) {
	f := newHeldFixture(t)
	f.pane().setUnsaved(true)
	f.w.NavigateTo(DestinationSettings)
	f.tt.Frame()
	if err := f.tt.Click("Sign out"); err != nil {
		t.Fatalf("click Sign out: %v", err)
	}
	waitWorkspaceUntil(t, f.tt, func() bool { return f.tt.HasText(removalBodyText) && f.tt.HasText(unsavedNoticeText) }, "the question with the notice")

	f.pane().setUnsaved(false)
	waitWorkspaceUntil(t, f.tt, func() bool { return !f.tt.HasText(unsavedNoticeText) }, "the notice to go with the message")
}

func TestAccountsAreTheSameWhenAPaneWouldReadTheSame(t *testing.T) {
	base := otherPreviewAccount(t)
	full, graph := domainaccount.FullAccessCapabilities(), appaccount.ProviderMicrosoftGraph
	build := func(identity domainaccount.Identity, caps domainaccount.Capabilities, kind appaccount.ProviderKind, id domainshared.AccountID) appaccount.ConnectedAccount {
		profile, err := domainaccount.NewProfile(id, identity, caps)
		if err != nil {
			t.Fatalf("profile: %v", err)
		}
		return appaccount.ConnectedAccount{Profile: profile, ProviderKind: kind}
	}
	identity := domainaccount.Identity{DisplayName: "Second Account", MailboxAddress: "second@example.test", UserPrincipalName: "second@example.test"}
	with := func(change func(*domainaccount.Identity)) domainaccount.Identity {
		changed := identity
		change(&changed)
		return changed
	}
	otherID, err := domainshared.NewAccountID("third-account")
	if err != nil {
		t.Fatalf("account id: %v", err)
	}
	id := base.Profile.ID()
	if !sameAccount(base, build(identity, full, graph, id)) {
		t.Error("an account built twice differs")
	}
	for name, other := range map[string]appaccount.ConnectedAccount{
		"name":                  build(with(func(i *domainaccount.Identity) { i.DisplayName = "Renamed" }), full, graph, id),
		"capabilities":          build(identity, domainaccount.ReadOnlyMailCapabilities(), graph, id),
		"provider":              build(identity, full, appaccount.ProviderExchangeEws, id),
		"sign-in name":          build(with(func(i *domainaccount.Identity) { i.UserPrincipalName = "other@example.test" }), full, graph, id),
		"mailbox":               build(with(func(i *domainaccount.Identity) { i.MailboxAddress = "other@example.test" }), full, graph, id),
		"aliases":               build(with(func(i *domainaccount.Identity) { i.Aliases = []string{"alias@example.test"} }), full, graph, id),
		"identifier of account": build(identity, full, graph, otherID),
	} {
		if sameAccount(base, other) {
			t.Errorf("a changed %s is the same account", name)
		}
	}
}
