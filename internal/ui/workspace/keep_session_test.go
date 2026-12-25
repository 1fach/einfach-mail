package workspace

import (
	"context"
	"testing"

	"github.com/egoist/mygo/ui"

	appaccount "einfach-mail/internal/application/account"
	uiaccount "einfach-mail/internal/ui/account"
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
	waitWorkspaceUntil(t, f.tt, func() bool { return w.Destination() == DestinationCalendar && w.kept != nil }, "Mail kept under Calendar")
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
	if !f.pane().closed.Load() || f.w.kept != nil || f.w.Session() != nil {
		t.Errorf("a pane or the session outlived the sign-out: closed %v, kept %v", f.pane().closed.Load(), f.w.kept != nil)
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
		"permission review": func(f *heldFixture) { f.w.reviewPermission(appaccount.PermissionMailReadWrite) },
	}
	for name, run := range cases {
		t.Run(name, func(t *testing.T) {
			f := newHeldFixture(t)
			pane := f.pane()
			run(f)
			waitWorkspaceUntil(t, f.tt, func() bool { return pane.closed.Load() }, "the hidden pane to close")
			if f.w.kept != nil && f.w.kept.pane == HideablePane(pane) {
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
	if f.w.kept != nil || f.w.pageDest != DestinationMail {
		t.Errorf("kept %v, page %v", f.w.kept != nil, f.w.pageDest)
	}
}

func TestAHiddenPaneMadeForAnotherAccountStateIsNotBroughtBack(t *testing.T) {
	f := newHeldFixture(t)
	pane := f.pane()
	// The same account, with new permissions, as after a review.
	changed := f.w.kept.account
	changed.ProviderKind = appaccount.ProviderExchangeEws
	f.w.Account().SetConnectedAccountForPreview(changed)

	f.w.NavigateTo(DestinationMail)
	waitWorkspaceUntil(t, f.tt, func() bool { return f.w.Destination() == DestinationMail && f.w.activePane != nil }, "Mail")

	if !pane.closed.Load() || len(f.panes) != 2 || pane.shows != 0 {
		t.Errorf("the stale pane was shown again: closed %v, panes %d, shows %d", pane.closed.Load(), len(f.panes), pane.shows)
	}
}
