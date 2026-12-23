package workspace

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/components"
)

// togglePane is a pane that builds the sidebar toggle in its own header strip,
// as the Mail pane does.
type togglePane struct{ *testFeaturePane }

func (p *togglePane) OwnsSidebarToggle() bool { return true }

func (p *togglePane) BuildContent(c *ui.Context, mode components.NavigationMode) {
	p.args.BuildSidebarToggle(c)
	p.testFeaturePane.BuildContent(c, mode)
}

func countButtons(tt *ui.Tester, name string) int {
	n := 0
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleButton && info.Name == name && !info.Offscreen {
			n++
		}
	}
	return n
}

func TestPaneSetUnreadLightsTheMailRailDot(t *testing.T) {
	f := newShellFixture(t, 1280, 800)
	f.openMail(t)
	args := f.mailPanes[0].args
	if args.SetUnread == nil {
		t.Fatal("the Mail pane is not given SetUnread")
	}
	args.SetUnread(true)
	f.tt.Frame()
	if _, ok := f.tt.AccessByRole(ui.RoleButton, "Mail, unread"); !ok {
		t.Fatalf("the rail shows no unread dot after the pane reported unread mail; texts %q", f.tt.Texts())
	}
	args.SetUnread(false)
	f.tt.Frame()
	if _, ok := f.tt.AccessByRole(ui.RoleButton, "Mail"); !ok {
		t.Fatal("the rail dot did not clear")
	}
}

func TestSignOutClearsTheUnreadDotThePaneReported(t *testing.T) {
	f := newShellFixture(t, 1280, 800)
	f.openMail(t)
	f.mailPanes[0].args.SetUnread(true)
	f.w.releaseSession()
	if f.w.unread[DestinationMail] {
		t.Error("the unread dot of the account that was dropped is still lit")
	}
}

func TestAPaneThatOwnsTheSidebarToggleLeavesTheTitleBarWithoutOne(t *testing.T) {
	f := newShellFixture(t, 1280, 800)
	f.w.mailFactory = func(args FeatureViewArgs) FeaturePane {
		p := &togglePane{&testFeaturePane{name: "Mail", args: args, folder: "Inbox"}}
		f.mailPanes = append(f.mailPanes, p.testFeaturePane)
		return p
	}
	f.openMail(t)
	f.tt.Frame()

	if got := countButtons(f.tt, "Hide sidebar"); got != 1 {
		t.Fatalf("%d sidebar toggles are shown, want only the pane's own", got)
	}
	main, _ := f.tt.AccessByRole(ui.RoleMain, "")
	toggle, ok := f.tt.AccessByRole(ui.RoleButton, "Hide sidebar")
	if !ok {
		t.Fatal("the pane's toggle is not shown")
	}
	if toggle.Bounds.X < main.Bounds.X {
		t.Errorf("the toggle sits at x=%v, left of the content (x=%v): it is still in the title bar or sidebar", toggle.Bounds.X, main.Bounds.X)
	}
	if err := f.tt.Click("Hide sidebar"); err != nil {
		t.Fatalf("collapse with the pane's toggle: %v", err)
	}
	if !f.w.SidebarCollapsed() {
		t.Error("the pane's own toggle did not collapse the sidebar")
	}
	if got := countButtons(f.tt, "Show sidebar"); got != 1 {
		t.Errorf("%d Show sidebar toggles after collapsing, want 1", got)
	}
}

func TestAPaneWithoutItsOwnToggleKeepsTheTitleBarToggle(t *testing.T) {
	f := newShellFixture(t, 1280, 800)
	f.openMail(t)
	if got := countButtons(f.tt, "Hide sidebar"); got != 1 {
		t.Fatalf("%d sidebar toggles, want the title bar's one", got)
	}
	main, _ := f.tt.AccessByRole(ui.RoleMain, "")
	toggle, _ := f.tt.AccessByRole(ui.RoleButton, "Hide sidebar")
	if toggle.Bounds.Y >= main.Bounds.Y {
		t.Errorf("the toggle sits at y=%v, inside the content (y=%v), not the title bar", toggle.Bounds.Y, main.Bounds.Y)
	}
}
