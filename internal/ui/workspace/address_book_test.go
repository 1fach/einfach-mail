package workspace

import (
	"errors"
	"testing"

	"github.com/egoist/mygo/ui"
)

type addressBookFixture struct {
	w           *Workspace
	tt          *ui.Tester
	mailPanes   []*testFeaturePane
	bookPanes   []*testFeaturePane
	openedCount func() int32
}

func newAddressBookFixture(t *testing.T) *addressBookFixture {
	t.Helper()
	w, opener, _, _ := newConnectedTestWorkspace(t, false)
	f := &addressBookFixture{w: w, openedCount: opener.openCalls.Load}
	w.mailFactory = func(args FeatureViewArgs) FeaturePane {
		p := &testFeaturePane{name: "Mail", args: args}
		f.mailPanes = append(f.mailPanes, p)
		return p
	}
	w.contactsFactory = func(args FeatureViewArgs) FeaturePane {
		p := &testFeaturePane{name: "Address Book", args: args}
		f.bookPanes = append(f.bookPanes, p)
		return p
	}
	f.tt = newTester(t, w.Build, 1280, 800)
	closeSettingsToMail(t, f.tt)
	waitWorkspaceUntil(t, f.tt, func() bool { return w.Destination() == DestinationMail && len(f.mailPanes) == 1 }, "Mail pane open")
	return f
}

func (f *addressBookFixture) openAddressBook(t *testing.T) *testFeaturePane {
	t.Helper()
	f.tt.Key(ui.Cmd, ui.Key3)
	waitWorkspaceUntil(t, f.tt, func() bool { return f.w.Destination() == DestinationAddressBook }, "Address Book open")
	return f.bookPanes[len(f.bookPanes)-1]
}

func TestAddressBookIsThirdOnTheRailAndOpensWithCmd3(t *testing.T) {
	f := newAddressBookFixture(t)
	rail, _ := f.tt.AccessByRole(ui.RoleNavigation, "Destinations")
	var order []string
	for _, info := range f.tt.AccessAll() {
		if info.Role == ui.RoleButton && info.Bounds.X >= rail.Bounds.X && info.Bounds.X < rail.Bounds.X+rail.Bounds.W &&
			info.Bounds.Y >= rail.Bounds.Y && info.Bounds.Y < rail.Bounds.Y+rail.Bounds.H {
			order = append(order, info.Name)
		}
	}
	want := []string{"Mail", "Calendar", "Address Book", "Settings"}
	if len(order) != len(want) {
		t.Fatalf("rail buttons = %q, want %q", order, want)
	}
	for i := range want {
		if order[i] != want[i] {
			t.Fatalf("rail buttons = %q, want %q", order, want)
		}
	}

	book := f.openAddressBook(t)
	if book.args.ComposeTo == nil {
		t.Error("the Address Book pane was built without ComposeTo")
	}
	if !f.mailPanes[0].closed.Load() {
		t.Error("the Mail pane stayed open under the Address Book")
	}
	if button, ok := f.tt.AccessByRole(ui.RoleButton, "Address Book"); !ok || button.Current != ui.CurrentPage {
		t.Errorf("the rail's Address Book = %+v (ok=%t), want the current page", button, ok)
	}
	if got := f.w.Destination().navID(); got != "nav-address-book" {
		t.Errorf("Address Book nav ID = %q, want nav-address-book", got)
	}
}

func TestComposeToOpensMailWithTheAddress(t *testing.T) {
	f := newAddressBookFixture(t)
	book := f.openAddressBook(t)

	book.args.ComposeTo("claire@example.test")
	waitWorkspaceUntil(t, f.tt, func() bool { return f.w.Destination() == DestinationMail && len(f.mailPanes) == 2 }, "Mail reopened")
	if got := f.mailPanes[1].args.InitialComposeTo; got != "claire@example.test" {
		t.Errorf("Mail was built with InitialComposeTo %q, want the address", got)
	}
	if !book.closed.Load() {
		t.Error("the Address Book pane stayed open under Mail")
	}
	if f.w.pendingComposeTo != "" {
		t.Errorf("pendingComposeTo = %q after Mail took it", f.w.pendingComposeTo)
	}
	if f.openedCount() != 1 {
		t.Errorf("the session was opened %d times, want it shared", f.openedCount())
	}

	// The address belongs to that one hand-off.
	f.openAddressBook(t)
	f.tt.Key(ui.Cmd, ui.Key1)
	waitWorkspaceUntil(t, f.tt, func() bool { return f.w.Destination() == DestinationMail && len(f.mailPanes) == 3 }, "Mail reopened again")
	if got := f.mailPanes[2].args.InitialComposeTo; got != "" {
		t.Errorf("the next Mail was built with InitialComposeTo %q, want none", got)
	}
}

func TestComposeToIsDroppedWhenTheWorkspaceLetsGo(t *testing.T) {
	for name, drop := range map[string]func(*Workspace){
		"sign-out":        func(w *Workspace) { w.onSignOutRequested() },
		"restore started": func(w *Workspace) { w.onRestoreStarted() },
		"close":           func(w *Workspace) { w.Close() },
	} {
		t.Run(name, func(t *testing.T) {
			f := newAddressBookFixture(t)
			f.w.commit(func() { f.w.pendingComposeTo = "claire@example.test" })
			drop(f.w)
			if f.w.pendingComposeTo != "" {
				t.Errorf("pendingComposeTo = %q after %s", f.w.pendingComposeTo, name)
			}
		})
	}
}

func TestComposeToIsDroppedWhenOpeningTheSectionFails(t *testing.T) {
	f := newAddressBookFixture(t)
	acc, ok := f.w.Account().ConnectedAccount()
	if !ok {
		t.Fatal("expected a connected account")
	}
	f.w.commit(func() {
		f.w.opening = true
		f.w.openingTarget = DestinationMail
		f.w.pendingComposeTo = "claire@example.test"
	})
	f.w.finishOpenContent(f.w.openGen, DestinationMail, acc, nil, errors.New("open failed"))
	if f.w.pendingComposeTo != "" {
		t.Errorf("pendingComposeTo = %q after the section failed to open", f.w.pendingComposeTo)
	}
}

func TestComposeToIsDroppedWhenNoSectionCanOpen(t *testing.T) {
	t.Run("no connected account", func(t *testing.T) {
		w := NewWorkspace(Options{})
		w.pendingComposeTo = "claire@example.test"
		w.openAccountContent(DestinationMail)
		if w.pendingComposeTo != "" {
			t.Errorf("pendingComposeTo = %q after an open with no account", w.pendingComposeTo)
		}
	})
	t.Run("no session factory", func(t *testing.T) {
		f := newAddressBookFixture(t)
		f.w.commit(func() {
			f.w.releaseSession()
			f.w.sessionFactory = nil
			f.w.pendingComposeTo = "claire@example.test"
		})
		f.w.openAccountContent(DestinationMail)
		if f.w.pendingComposeTo != "" {
			t.Errorf("pendingComposeTo = %q after an open with no session factory", f.w.pendingComposeTo)
		}
	})
}

func TestAStaleOpenFinishingKeepsTheNewerComposeTo(t *testing.T) {
	f := newAddressBookFixture(t)
	acc, ok := f.w.Account().ConnectedAccount()
	if !ok {
		t.Fatal("expected a connected account")
	}
	f.w.commit(func() {
		f.w.opening = true
		f.w.openingTarget = DestinationMail
		f.w.pendingComposeTo = "newer@example.test"
	})
	f.w.finishOpenContent(f.w.openGen+1, DestinationMail, acc, nil, nil)
	if f.w.pendingComposeTo != "newer@example.test" {
		t.Errorf("pendingComposeTo = %q after a stale open finished, want the newer address kept", f.w.pendingComposeTo)
	}
}

func TestComposeToWaitsOutAPaneThatCannotBeLeft(t *testing.T) {
	f := newAddressBookFixture(t)
	f.w.contactsFactory = func(args FeatureViewArgs) FeaturePane {
		p := &testFeaturePane{name: "Address Book", args: args}
		f.bookPanes = append(f.bookPanes, p)
		return busyPane{testFeaturePane: p}
	}
	f.openAddressBook(t)
	f.bookPanes[len(f.bookPanes)-1].args.ComposeTo("claire@example.test")
	if f.w.pendingComposeTo != "" || f.w.Destination() != DestinationAddressBook || len(f.mailPanes) != 1 {
		t.Errorf("ComposeTo over a busy pane left pending %q in %v with %d Mail panes",
			f.w.pendingComposeTo, f.w.Destination(), len(f.mailPanes))
	}
}

func TestComposeToIgnoresACloseWorkspace(t *testing.T) {
	f := newAddressBookFixture(t)
	book := f.openAddressBook(t)
	f.w.Close()
	book.args.ComposeTo("claire@example.test")
	if f.w.pendingComposeTo != "" || len(f.mailPanes) != 1 {
		t.Errorf("ComposeTo after Close left pending %q and %d Mail panes", f.w.pendingComposeTo, len(f.mailPanes))
	}
}

func TestOpeningAddressBookHasItsOwnLabel(t *testing.T) {
	w := NewWorkspace(Options{})
	w.opening, w.openingTarget = true, DestinationAddressBook
	if got := w.openingLabel(); got != "Opening address book…" {
		t.Errorf("openingLabel = %q", got)
	}
}
