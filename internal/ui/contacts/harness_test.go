package contacts

import (
	"fmt"
	"slices"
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
	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/theme"
)

// featurePane is what the workspace needs of a destination, which this package
// may not import.
type featurePane interface {
	BuildContent(mode func() components.NavigationMode)
	BuildNavigation()
	Follow()
	CanNavigateAway() bool
	SetAccount(appaccount.ConnectedAccount)
	Close()
	OwnsSidebarToggle() bool
}

var _ featurePane = (*View)(nil)

// newTester also checks, when the test ends, that nothing the window ran read a
// signal untracked, made an effect that follows nothing or wrote a signal in a
// binding.
func newTester(t *testing.T, view func(), width, height float32, options ...ui.TesterOptions) *ui.Tester {
	t.Helper()
	var chosen ui.TesterOptions
	if len(options) > 0 {
		chosen = options[0]
	}
	tt := ui.NewTesterWith(view, width, height, chosen)
	t.Cleanup(func() {
		for what, found := range map[string][]string{
			"untracked reads":        tt.Untracked(),
			"effects without inputs": tt.StaticEffects(),
			"writes in bindings":     tt.OwnedWrites(),
		} {
			if len(found) > 0 {
				t.Errorf("%s: %q", what, found)
			}
		}
	})
	return tt
}

func installTheme() {
	theme.Install(components.Fixed(theme.AppearanceSystem), components.Fixed(false))
}

func capabilities(actions ...domainaccount.MailAction) domainaccount.Capabilities {
	return domainaccount.NewCapabilities(
		domainaccount.NewMailCapabilities(actions...),
		domainaccount.ViewOnlyCalendarCapabilities(),
	)
}

// readAndSend can read contacts and send mail.
func readAndSend() domainaccount.Capabilities {
	return capabilities(domainaccount.MailActionReadContacts, domainaccount.MailActionSend)
}

func recipient(t testing.TB, address string) domainmail.Recipient {
	t.Helper()
	r, err := domainmail.ParseRecipient(address)
	if err != nil {
		t.Fatalf("ParseRecipient(%q): %v", address, err)
	}
	return r
}

func contact(t testing.TB, id, name string, addresses ...string) domainmail.Contact {
	t.Helper()
	recipients := make([]domainmail.Recipient, len(addresses))
	for i, address := range addresses {
		recipients[i] = recipient(t, address)
	}
	c, err := domainmail.NewContact(id, name, recipients)
	if err != nil {
		t.Fatalf("NewContact(%q): %v", id, err)
	}
	return c
}

// sampleContacts are out of order on purpose: a lower-case name, a nameless
// contact on each of two letters, a contact with two addresses and one that
// belongs under #.
func sampleContacts(t testing.TB) []domainmail.Contact {
	return []domainmail.Contact{
		contact(t, "claire", "Claire Example", "claire@example.test"),
		contact(t, "zed", "", "zed@example.test"),
		contact(t, "elena", "Elena Example", "elena@example.test", "elena.alt@example.test"),
		contact(t, "adam", "adam Example", "adam@example.test"),
		contact(t, "digits", "1Password Team", "team@example.test"),
		contact(t, "bob", "", "bob@example.test"),
	}
}

type fixtureOptions struct {
	caps     domainaccount.Capabilities
	provider appaccount.ProviderKind
	contacts []domainmail.Contact
	// prepare changes the cache before the view reads it.
	prepare func(*applicationtest.MailCache)
	// wrapCache replaces the cache the workflow reads.
	wrapCache func(*applicationtest.MailCache) appmail.MailCache
	// noWorkflow gives the view no session.
	noWorkflow    bool
	noSidebar     bool
	width, height float32
	// textScale is the text size factor. Zero is the usual size.
	textScale float32
	postUI    func(func())
}

type fixture struct {
	cache    *applicationtest.MailCache
	view     *View
	tt       *ui.Tester
	composed []string
	toggles  int
}

func newFixture(t *testing.T, o fixtureOptions) *fixture {
	t.Helper()
	if o.caps == (domainaccount.Capabilities{}) {
		o.caps = readAndSend()
	}
	if o.provider == 0 {
		o.provider = appaccount.ProviderMicrosoftGraph
	}
	if o.width == 0 {
		o.width, o.height = 1280, 800
	}
	accountID := applicationtest.AccountID("contacts-ui")
	profile, err := domainaccount.NewProfile(accountID, domainaccount.Identity{
		DisplayName:       "Ada Example",
		MailboxAddress:    "ada@example.test",
		UserPrincipalName: "ada@example.test",
	}, o.caps)
	if err != nil {
		t.Fatalf("new profile: %v", err)
	}
	f := &fixture{cache: applicationtest.NewMailCache(accountID)}
	f.cache.SeedContacts(o.contacts...)
	if o.prepare != nil {
		o.prepare(f.cache)
	}
	var workflow *appmail.MailWorkflow
	if !o.noWorkflow {
		var cache appmail.MailCache = f.cache
		if o.wrapCache != nil {
			cache = o.wrapCache(f.cache)
		}
		workflow = appmail.NewMailWorkflow(accountID, applicationtest.NewMailProvider(), cache,
			appshared.NewReservationRegistry(), appshared.NewAccountRecovery())
	}
	opts := Options{
		Account:     appaccount.ConnectedAccount{Profile: profile, ProviderKind: o.provider},
		Workflow:    workflow,
		PostUI:      o.postUI,
		OnComposeTo: func(address string) { f.composed = append(f.composed, address) },
	}
	if !o.noSidebar {
		opts.BuildSidebarToggle = func() {
			f.toggles++
			ui.Button("").Key("test-sidebar-toggle").Label("Sidebar toggle")
		}
	}
	f.view = NewView(opts)
	t.Cleanup(f.view.Close)
	f.tt = newTester(t, f.render, o.width, o.height, ui.TesterOptions{Preferences: ui.Preferences{TextScale: o.textScale}})
	return f
}

func (f *fixture) render() {
	installTheme()
	size := ui.Current().Size()
	mode := func() components.NavigationMode { return components.NavigationModeFor(size.Get().Width) }
	ui.Row().Key("test-shell").Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.Show(func() bool { return mode() == components.NavExpanded }, func() {
			ui.Column().Key("test-nav").Style(s.Width(components.ExpandedPaneWidth), s.Height(s.Fill), s.NoShrink(true)).Children(f.view.BuildNavigation)
		})
		ui.Column().Key("test-content").Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill)).Children(func() {
			f.view.BuildContent(mode)
		})
	})
	components.FeedbackHost()
}

// loaded waits for the contacts to show, which takes a read off the main
// thread.
func (f *fixture) loaded(t *testing.T) {
	t.Helper()
	waitUntil(t, f.tt, func() bool { return f.view.state != contactsLoading }, "the contacts to load")
	f.tt.Frame()
}

func waitUntil(t *testing.T, tt *ui.Tester, cond func() bool, desc string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s; texts=%q", desc, tt.Texts())
}

// option finds the list row named name.
func option(tt *ui.Tester, name string) (ui.AccessInfo, bool) {
	for _, info := range tt.AccessAll() {
		if (info.Role == ui.RoleOption || info.Role == ui.RoleListItem) && info.Name == name {
			return info, true
		}
	}
	return ui.AccessInfo{}, false
}

func (f *fixture) clickOption(t *testing.T, name string) {
	t.Helper()
	info, ok := option(f.tt, name)
	if !ok {
		t.Fatalf("no row named %q; texts=%q", name, f.tt.Texts())
	}
	f.tt.ClickAt(info.Bounds.Center())
}

func (f *fixture) button(t *testing.T, name string) ui.AccessInfo {
	t.Helper()
	info, ok := f.tt.AccessByRole(ui.RoleButton, name)
	if !ok {
		t.Fatalf("no button named %q; texts=%q", name, f.tt.Texts())
	}
	return info
}

func (f *fixture) clickButton(t *testing.T, name string) {
	t.Helper()
	f.tt.ClickAt(f.button(t, name).Bounds.Center())
}

// buttonsNamed returns the buttons with name, top to bottom.
func (f *fixture) buttonsNamed(name string) []ui.AccessInfo {
	var found []ui.AccessInfo
	for _, info := range f.tt.AccessAll() {
		if info.Role == ui.RoleButton && info.Name == name {
			found = append(found, info)
		}
	}
	slices.SortFunc(found, func(a, b ui.AccessInfo) int { return int(a.Bounds.Y - b.Bounds.Y) })
	return found
}

func (f *fixture) shownLabels() []string {
	labels := make([]string, len(f.view.shown))
	for i, c := range f.view.shown {
		labels[i] = label(c)
	}
	return labels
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

func menuEntries(tt *ui.Tester) []ui.AccessInfo {
	var panel ui.Rect
	var entries []ui.AccessInfo
	open := false
	for _, info := range tt.AccessAll() {
		switch {
		case info.Role == ui.RoleMenu:
			panel, open = info.Bounds, true
		case !open:
		case info.Role == ui.RoleMenuItem:
			entries = append(entries, info)
		case info.Role == ui.RoleSeparator && info.Bounds.X >= panel.X && info.Bounds.X+info.Bounds.W <= panel.X+panel.W:
			entries = append(entries, info)
		}
	}
	return entries
}

// shownMenu lists the open menu's labels, with "-" for a separator, and nothing
// while no menu shows.
func shownMenu(tt *ui.Tester) []string {
	var labels []string
	for _, item := range menuEntries(tt) {
		if item.Role == ui.RoleSeparator {
			labels = append(labels, "-")
		} else {
			labels = append(labels, item.Name)
		}
	}
	return labels
}

func chooseMenuItem(tt *ui.Tester, name string) error {
	tt.Frame()
	for _, item := range menuEntries(tt) {
		if item.Role == ui.RoleMenuItem && item.Name == name {
			tt.ClickAt(item.Bounds.Center())
			tt.Frame()
			return nil
		}
	}
	return fmt.Errorf("menu %q has no item %q", shownMenu(tt), name)
}
