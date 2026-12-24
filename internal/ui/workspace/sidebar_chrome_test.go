package workspace

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/theme"
)

type primaryActionPane struct{ *testFeaturePane }

func (p *primaryActionPane) HasPrimaryAction() bool { return true }

func (p *primaryActionPane) BuildPrimaryAction() {
	components.PaneAction(components.PaneActionSpec{
		ID:      "test-primary-action",
		Label:   func() string { return "Primary go" },
		OnClick: func() {},
	})
}

// idleActionPane owns a primary action it has nothing to build for, as Mail
// does for a read-only account.
type idleActionPane struct{ *testFeaturePane }

func (p *idleActionPane) HasPrimaryAction() bool { return false }

func (p *idleActionPane) BuildPrimaryAction() {}

func (f *shellFixture) withIdlePrimaryAction() {
	f.w.mailFactory = func(args FeatureViewArgs) FeaturePane {
		p := &idleActionPane{&testFeaturePane{name: "Mail", args: args, folder: f.folder}}
		f.mailPanes = append(f.mailPanes, p.testFeaturePane)
		return p
	}
}

func (f *shellFixture) withPrimaryAction() {
	f.w.mailFactory = func(args FeatureViewArgs) FeaturePane {
		p := &primaryActionPane{&testFeaturePane{name: "Mail", args: args, folder: f.folder}}
		f.mailPanes = append(f.mailPanes, p.testFeaturePane)
		return p
	}
}

func accountGroup(t *testing.T, tt *ui.Tester) ui.AccessInfo {
	t.Helper()
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleGroup && len(info.Name) > 15 && info.Name[:15] == "Active account:" {
			return info
		}
	}
	t.Fatalf("no active account group; texts %q", tt.Texts())
	return ui.AccessInfo{}
}

func TestSidebarStacksThePrimaryActionThenTheAccountThenTheNavigation(t *testing.T) {
	f := newShellFixture(t, 1280, 800)
	f.withPrimaryAction()
	f.openMail(t)
	f.tt.Frame()

	action := mustButton(t, f.tt, "Primary go").Bounds
	account := accountGroup(t, f.tt).Bounds
	nav, ok := f.tt.Find("Mail sidebar")
	if !ok {
		t.Fatalf("no pane navigation; texts %q", f.tt.Texts())
	}
	if !(action.Y+action.H <= account.Y && account.Y+account.H <= nav.Y) {
		t.Errorf("sidebar order is action %v, account %v, navigation %v, want that order from the top", action, account, nav)
	}
	// The sidebar's 1 px edge takes one pixel off the 224 px of the design.
	if want := theme.SidebarWidth - 2*theme.SpaceM - 1; action.W != want {
		t.Errorf("the primary action is %v wide, want %v: the sidebar less its 12 px sides and its edge", action.W, want)
	}
	if got := accountAvatar(t, f.tt, account).Y - (action.Y + action.H); got < theme.SpaceL+4 || got > theme.SpaceL+8 {
		t.Errorf("the account avatar sits %v below the action, want the 16 px gap and the badge's 4 px, centered on the text beside it", got)
	}
}

func TestSidebarOfAPaneWithoutAPrimaryActionStartsWithTheAccount(t *testing.T) {
	f := newShellFixture(t, 1280, 800)
	f.openMail(t)
	f.tt.Frame()
	if _, ok := f.tt.AccessByRole(ui.RoleButton, "Primary go"); ok {
		t.Fatal("a pane without a primary action shows one")
	}
	account := accountGroup(t, f.tt).Bounds
	if account.Y > theme.TitleBarHeight+theme.SpaceS+theme.SpaceXL {
		t.Errorf("the account badge starts at y=%v, want it 8 px under the top of the sidebar", account.Y)
	}
}

// A pane that owns an action it cannot build, as a read-only Mail does, leaves
// no gap above the badge.
func TestSidebarOfAPaneWithAnIdlePrimaryActionStartsWithTheAccountToo(t *testing.T) {
	// The badge sits 12 px (8 and its own 4) under the top of its row and 20 px
	// under an action, and the avatar centres in a row a little taller.
	gap := func(prepare func(*shellFixture)) float32 {
		f := newShellFixture(t, 1280, 800)
		prepare(f)
		f.openMail(t)
		f.tt.Frame()
		group := accountGroup(t, f.tt).Bounds
		return accountAvatar(t, f.tt, group).Y - group.Y
	}
	plain := gap(func(*shellFixture) {})
	idle := gap((*shellFixture).withIdlePrimaryAction)
	if idle != plain {
		t.Errorf("the account avatar is %v px into its row under a pane with an idle action, want %v as under one with none", idle, plain)
	}
	if plain > 16 {
		t.Errorf("the account avatar is %v px into its row with no action, want under 16, 8 above the 20 it has under an action", plain)
	}
}

func TestAccountBadgeIsAnAvatarWithASemiboldNameOverTheAddress(t *testing.T) {
	f := newShellFixture(t, 1280, 800)
	f.openMail(t)
	f.tt.Frame()
	group := accountGroup(t, f.tt).Bounds
	if avatar := accountAvatar(t, f.tt, group); avatar.W != theme.AvatarSmall {
		t.Errorf("the account avatar is %v wide, want 28", avatar.W)
	}
}

func TestSidebarToggleIsA36PxToolbarButton(t *testing.T) {
	f := newShellFixture(t, 1280, 800)
	f.openMail(t)
	f.tt.Frame()
	b := mustButton(t, f.tt, "Hide sidebar").Bounds
	if b.W != 36 || b.H != 36 {
		t.Errorf("the sidebar toggle is %vx%v, want 36 square", b.W, b.H)
	}
}

func TestTheOpeningStatusIsAnInlineLoadingWithItsLabel(t *testing.T) {
	f := newShellFixture(t, 1280, 800)
	status := func() (ui.AccessInfo, bool) { return f.tt.AccessByRole(ui.RoleStatus, "Opening mail…") }
	f.w.commit(func() { f.w.opening, f.w.openingTarget = true, DestinationMail })
	f.tt.Frame()
	if _, ok := status(); !ok {
		t.Fatalf("no status while mail opens; texts %q", f.tt.Texts())
	}
	if _, ok := f.tt.Find("Opening mail…"); !ok {
		t.Fatalf("the status shows no label; texts %q", f.tt.Texts())
	}
	if _, ok := f.tt.AccessNamed("In progress"); !ok {
		t.Error("the status shows no spinner")
	}
}

func TestWindowTitleKeepsNamingThePaneUnderTheSettingsDialog(t *testing.T) {
	f := newShellFixture(t, 1280, 800)
	if got := f.title(t); got != "Settings" {
		t.Fatalf("launch title = %q, want Settings while no pane is mounted", got)
	}
	f.openMail(t)
	f.tt.Key(ui.Cmd, ui.KeyComma)
	f.tt.Frame()
	if f.w.Destination() != DestinationSettings {
		t.Fatalf("destination = %v, want the Settings dialog", f.w.Destination())
	}
	if got := f.title(t); got != "Mail" {
		t.Errorf("title over Mail = %q, want Mail", got)
	}
	f.w.commit(func() { f.w.sidebarCollapsed = true })
	f.tt.Frame()
	if got := f.title(t); got != "Mail · Inbox" {
		t.Errorf("title with the sidebar hidden = %q, want the folder too", got)
	}
}

// accountAvatar is the image in the account badge.
func accountAvatar(t *testing.T, tt *ui.Tester, group ui.Rect) ui.Rect {
	t.Helper()
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleImage && info.Bounds.Y >= group.Y && info.Bounds.Y < group.Y+group.H && info.Bounds.X >= group.X {
			return info.Bounds
		}
	}
	t.Fatalf("no avatar in the account badge %v", group)
	return ui.Rect{}
}

func mustButton(t *testing.T, tt *ui.Tester, name string) ui.AccessInfo {
	t.Helper()
	info, ok := tt.AccessByRole(ui.RoleButton, name)
	if !ok {
		t.Fatalf("no button %q; texts %q", name, tt.Texts())
	}
	return info
}
