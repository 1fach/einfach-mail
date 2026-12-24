package contacts

import (
	"context"
	"errors"
	"fmt"
	"image/color"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	appaccount "einfach-mail/internal/application/account"
	"einfach-mail/internal/application/applicationtest"
	appmail "einfach-mail/internal/application/mail"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

func TestSupportedAccountListsSortedContactsWithTheCount(t *testing.T) {
	f := newFixture(t, fixtureOptions{contacts: sampleContacts(t)})
	f.loaded(t)

	want := []string{"adam Example", "bob@example.test", "Claire Example", "Elena Example", "zed@example.test", "1Password Team"}
	if got := f.shownLabels(); !slices.Equal(got, want) {
		t.Fatalf("contacts = %q, want %q", got, want)
	}
	for _, name := range want {
		if _, ok := option(f.tt, name); !ok {
			t.Errorf("no row for %q; texts=%q", name, f.tt.Texts())
		}
	}
	if f.view.selectedID != "adam" {
		t.Errorf("selected = %q, want the first contact", f.view.selectedID)
	}
	all := f.button(t, "All contacts, 6")
	if all.Current != ui.CurrentPage {
		t.Errorf("All contacts is not the current page: %+v", all)
	}
	for _, text := range f.tt.Texts() {
		if strings.Contains(text, "email addresses") || strings.Contains(text, "read-only") || strings.Contains(text, "Read-only") {
			t.Errorf("boilerplate text %q", text)
		}
	}
	for _, create := range []string{"New contact", "Add contact", "Edit", "Delete"} {
		if f.tt.HasText(create) {
			t.Errorf("a read-only address book shows %q", create)
		}
	}
}

func TestNamelessContactFallsBackToItsAddress(t *testing.T) {
	f := newFixture(t, fixtureOptions{contacts: sampleContacts(t)})
	f.loaded(t)
	row, ok := option(f.tt, "bob@example.test")
	if !ok {
		t.Fatalf("the nameless contact has no row; texts=%q", f.tt.Texts())
	}
	if row.Description != "No display name" {
		t.Errorf("nameless row description = %q, want No display name", row.Description)
	}
	if !f.tt.HasText("No display name") {
		t.Errorf("the nameless row has no second line; texts=%q", f.tt.Texts())
	}
}

func TestLoadingShowsInPlaceAndTheCountWaitsForTheContacts(t *testing.T) {
	gate := make(chan struct{})
	f := newFixture(t, fixtureOptions{
		contacts:  sampleContacts(t),
		wrapCache: func(c *applicationtest.MailCache) appmail.MailCache { return &gatedCache{MailCache: c, gate: gate} },
	})
	f.tt.Frame()
	if !f.tt.HasText("Loading contacts…") {
		t.Fatalf("no loading text; texts=%q", f.tt.Texts())
	}
	f.button(t, "All contacts")
	close(gate)
	f.loaded(t)
	f.button(t, "All contacts, 6")
	if f.tt.HasText("Loading contacts…") {
		t.Error("the loading text stayed after the contacts came")
	}
}

type gatedCache struct {
	*applicationtest.MailCache
	gate    chan struct{}
	started chan struct{}
}

func (c *gatedCache) ListContacts(ctx context.Context, account domainshared.AccountID) ([]domainmail.Contact, error) {
	if c.started != nil {
		c.started <- struct{}{}
	}
	<-c.gate
	return c.MailCache.ListContacts(ctx, account)
}

func TestExchangeAccountExplainsItHasNoContactsAndNeverReadsTheCache(t *testing.T) {
	f := newFixture(t, fixtureOptions{
		caps:     capabilities(domainaccount.MailActionSend),
		provider: appaccount.ProviderExchangeEws,
		contacts: sampleContacts(t),
	})
	f.tt.Frame()
	for _, want := range []string{
		"Contacts aren't available for this account",
		"Einfach Mail can't read contacts from Exchange Server accounts. Mail and Calendar work as usual.",
	} {
		if !f.tt.HasText(want) {
			t.Errorf("missing %q; texts=%q", want, f.tt.Texts())
		}
	}
	if f.view.state != contactsUnsupported {
		t.Errorf("state = %v, want unsupported at once", f.view.state)
	}
	if slices.Contains(f.cache.Calls(), "ListContacts") {
		t.Error("an account without contact access read the contact cache")
	}
}

func TestOtherUnsupportedAccountGetsTheShortExplanation(t *testing.T) {
	f := newFixture(t, fixtureOptions{caps: capabilities(domainaccount.MailActionSend)})
	f.tt.Frame()
	if !f.tt.HasText("Mail and Calendar work as usual.") || f.tt.HasText("Exchange Server") {
		t.Errorf("unexpected explanation; texts=%q", f.tt.Texts())
	}
}

func TestUnsupportedAccountShowsNoCountOrIndexAndKeepsTheToggleWhereTheSidebarIsHidden(t *testing.T) {
	for _, size := range [][2]float32{{1280, 800}, {640, 720}} {
		t.Run(fmt.Sprintf("%vx%v", size[0], size[1]), func(t *testing.T) {
			f := newFixture(t, fixtureOptions{
				caps: capabilities(domainaccount.MailActionSend), width: size[0], height: size[1],
			})
			f.tt.Frame()
			if size[0] >= 1280 {
				f.button(t, "All contacts")
			}
			for _, info := range f.tt.AccessAll() {
				if strings.HasPrefix(info.Name, "All contacts,") || strings.HasPrefix(info.Name, "Jump to") {
					t.Errorf("unsupported account shows %q", info.Name)
				}
			}
			if f.tt.HasText("0") || f.tt.HasText("Jump to") {
				t.Errorf("unsupported account shows a zero or the index; texts=%q", f.tt.Texts())
			}
			// The design has no strip over the message. The toggle stays only where
			// the sidebar is not shown, to bring it back.
			wantToggles := 0
			if size[0] < 1280 {
				wantToggles = 1
			}
			if toggles := len(f.buttonsNamed("Sidebar toggle")); toggles != wantToggles {
				t.Errorf("%d sidebar toggles at width %v, want %d", toggles, size[0], wantToggles)
			}
			if !f.view.OwnsSidebarToggle() {
				t.Error("OwnsSidebarToggle is false with a toggle")
			}
		})
	}
}

func TestOwnsSidebarToggleFollowsTheOption(t *testing.T) {
	f := newFixture(t, fixtureOptions{noSidebar: true})
	if f.view.OwnsSidebarToggle() {
		t.Error("OwnsSidebarToggle is true without a toggle")
	}
}

func TestJumpIndexScrollsAndSelectsAndDisablesEmptyLetters(t *testing.T) {
	f := newFixture(t, fixtureOptions{contacts: sampleContacts(t)})
	f.loaded(t)

	for _, letter := range []string{"A", "B", "C", "E", "Z", "#"} {
		if f.button(t, "Jump to "+letter).Disabled {
			t.Errorf("Jump to %s is disabled though it has contacts", letter)
		}
	}
	for _, letter := range []string{"D", "Q", "Y"} {
		if !f.button(t, "Jump to "+letter).Disabled {
			t.Errorf("Jump to %s is enabled though it has no contacts", letter)
		}
	}
	f.clickButton(t, "Jump to C")
	f.tt.Frame()
	if f.view.selectedID != "claire" {
		t.Errorf("selected after Jump to C = %q, want claire", f.view.selectedID)
	}
	f.clickButton(t, "Jump to #")
	f.tt.Frame()
	if f.view.selectedID != "digits" {
		t.Errorf("selected after Jump to # = %q, want digits", f.view.selectedID)
	}
	f.tt.ClickAt(f.button(t, "Jump to D").Bounds.Center())
	if f.view.selectedID != "digits" {
		t.Errorf("a disabled letter moved the selection to %q", f.view.selectedID)
	}
}

func manyContacts(t *testing.T) []domainmail.Contact {
	t.Helper()
	var contacts []domainmail.Contact
	for _, letter := range "ABCDEFGHIJKLMNOPQRSTUVWXYZ" {
		for i := range 8 {
			name := fmt.Sprintf("%c Person %d", letter, i)
			contacts = append(contacts, contact(t, fmt.Sprintf("%c%d", letter, i), name, fmt.Sprintf("%c%d@example.test", letter+32, i)))
		}
	}
	return contacts
}

func TestJumpScrollsALongListToTheLetter(t *testing.T) {
	f := newFixture(t, fixtureOptions{contacts: manyContacts(t)})
	f.loaded(t)
	inView := func(name string) bool {
		info, ok := option(f.tt, name)
		return ok && info.Bounds.H > 0 && !info.Offscreen
	}
	if inView("M Person 0") {
		t.Fatal("the M group is in view before the jump")
	}
	f.clickButton(t, "Jump to M")
	waitUntil(t, f.tt, func() bool { return inView("M Person 0") }, "the M group to scroll into view")
	// The M header sits at the top, with at most a sliver of the row before it.
	if inView("L Person 6") {
		t.Error("the group before M is still in view, so the jump did not land on the M header")
	}
	if f.view.selectedID != "M0" {
		t.Errorf("selected = %q, want the first M contact", f.view.selectedID)
	}
}

// TestArrowKeysScrollTheSelectedRowToTheTopOfALongList pins where each Down
// lands the row. The list aligns the row to its start, so no whole row shows
// above it.
func TestArrowKeysScrollTheSelectedRowToTheTopOfALongList(t *testing.T) {
	f := newFixture(t, fixtureOptions{contacts: manyContacts(t)})
	f.loaded(t)
	f.clickOption(t, "A Person 0")
	for _, want := range []string{
		"A Person 1", "A Person 2", "A Person 3", "A Person 4", "A Person 5", "A Person 6", "A Person 7",
		"B Person 0", "B Person 1", "B Person 2", "B Person 3",
	} {
		f.tt.Key(0, ui.KeyDown)
		f.tt.Frame()
		row, ok := option(f.tt, want)
		if !ok || row.Offscreen {
			t.Fatalf("%s is not in view after Down", want)
		}
		for _, info := range f.tt.AccessAll() {
			if info.Role == ui.RoleOption && info.Bounds.Y < row.Bounds.Y && info.Bounds.H >= row.Bounds.H/2 {
				t.Fatalf("%s at y=%v is not at the top: %q at y=%v shows above it", want, row.Bounds.Y, info.Name, info.Bounds.Y)
			}
		}
	}
	if row, ok := option(f.tt, "B Person 7"); !ok || row.Offscreen {
		t.Error("the rows after the selected one are not shown, so the row was not left at the top")
	}
}

func TestAllContactsClearsTheSearchAndGoesToTheTop(t *testing.T) {
	f := newFixture(t, fixtureOptions{contacts: sampleContacts(t)})
	f.loaded(t)
	if err := f.tt.Click("Search contacts"); err != nil {
		t.Fatalf("focus the search: %v", err)
	}
	f.tt.Type("elena")
	waitUntil(t, f.tt, func() bool { return len(f.view.shown) == 1 }, "the filter")
	f.clickButton(t, "All contacts, 6")
	f.tt.Frame()
	if f.view.query != "" || f.view.search.Peek() != "" || len(f.view.shown) != 6 {
		t.Errorf("after All contacts: query %q, field %q, %d shown", f.view.query, f.view.search.Peek(), len(f.view.shown))
	}
}

func TestSearchFiltersOnTheDeviceByNameOrAnyAddressIgnoringCase(t *testing.T) {
	f := newFixture(t, fixtureOptions{contacts: sampleContacts(t)})
	f.loaded(t)
	if err := f.tt.Click("Search contacts"); err != nil {
		t.Fatalf("focus the search: %v", err)
	}

	f.tt.Type("CLAIRE")
	waitUntil(t, f.tt, func() bool { return len(f.view.shown) == 1 }, "filter by name")
	if got := f.shownLabels(); !slices.Equal(got, []string{"Claire Example"}) {
		t.Fatalf("name filter = %q", got)
	}
	if _, ok := option(f.tt, "adam Example"); ok {
		t.Error("a filtered-out contact still has a row")
	}
	f.button(t, "All contacts, 6")

	f.clickButton(t, "Clear search")
	waitUntil(t, f.tt, func() bool { return len(f.view.shown) == 6 }, "the cleared search")
	if f.view.search.Peek() != "" {
		t.Errorf("the field still holds %q after clear", f.view.search.Peek())
	}

	if err := f.tt.Click("Search contacts"); err != nil {
		t.Fatalf("focus the search again: %v", err)
	}
	f.tt.Type("ELENA.ALT@")
	waitUntil(t, f.tt, func() bool { return len(f.view.shown) == 1 }, "filter by a secondary address")
	if got := f.shownLabels(); !slices.Equal(got, []string{"Elena Example"}) {
		t.Fatalf("secondary address filter = %q", got)
	}
	if f.view.selectedID != "elena" {
		t.Errorf("selected = %q, want the one match", f.view.selectedID)
	}

	f.tt.Key(0, ui.KeyEscape)
	waitUntil(t, f.tt, func() bool { return len(f.view.shown) == 6 }, "Escape to clear")

	// Only the name has this text, in another case, so the address cannot match.
	f.tt.Type("PASSWORD")
	waitUntil(t, f.tt, func() bool { return len(f.view.shown) == 1 }, "filter by a name alone")
	if got := f.shownLabels(); !slices.Equal(got, []string{"1Password Team"}) {
		t.Fatalf("name-only filter = %q", got)
	}
	f.tt.Key(0, ui.KeyEscape)
	waitUntil(t, f.tt, func() bool { return len(f.view.shown) == 6 }, "Escape to clear again")

	f.tt.Type("nobody")
	waitUntil(t, f.tt, func() bool { return f.tt.HasText("No matching contacts") }, "the empty result")
}

func TestEveryAddressShowsInProviderOrderWithOnePrimaryAndACopyButton(t *testing.T) {
	f := newFixture(t, fixtureOptions{contacts: sampleContacts(t)})
	f.loaded(t)
	f.clickOption(t, "Elena Example")
	f.tt.Frame()

	// The row repeats the primary address as its second line, so the detail's
	// order is read from the Copy buttons beside the addresses.
	copies := f.buttonsNamed("Copy address")
	second, ok := f.tt.Find("elena.alt@example.test")
	if !ok || len(copies) != 2 || second.Y < copies[1].Bounds.Y-8 || second.Y > copies[1].Bounds.Y+copies[1].Bounds.H {
		t.Fatalf("the second address is not on the second row: %v %+v; texts=%q", second, copies, f.tt.Texts())
	}
	if countText(f.tt, "Primary") != 1 {
		t.Errorf("Primary shows %d times, want once", countText(f.tt, "Primary"))
	}
	primary, _ := f.tt.Find("Primary")
	if primary.Y < copies[0].Bounds.Y-8 || primary.Y > copies[0].Bounds.Y+copies[0].Bounds.H {
		t.Errorf("Primary at y=%v is not on the first address row at y=%v", primary.Y, copies[0].Bounds.Y)
	}
	for i, address := range []string{"elena@example.test", "elena.alt@example.test"} {
		if d := copies[i].Description; !strings.Contains(d, "Copy address") || !strings.Contains(d, address) {
			t.Errorf("Copy address button %d description = %q, want the tooltip and %q", i, d, address)
		}
	}
	if countText(f.tt, "+1") != 1 {
		t.Errorf("the +1 badge shows %d times, want once on the row of the two-address contact", countText(f.tt, "+1"))
	}
	row, _ := option(f.tt, "Elena Example")
	more, _ := f.tt.Find("+1")
	if more.X < row.Bounds.X+row.Bounds.W*3/4 || more.X+more.W > row.Bounds.X+row.Bounds.W {
		t.Errorf("+1 at x=%v..%v is not at the trailing end of its row %+v", more.X, more.X+more.W, row.Bounds)
	}
	if f.tt.HasText("+2") {
		t.Error("a +2 badge shows with no three-address contact")
	}
}

// detailItem is the text or heading named name inside the contact pane.
func detailItem(t *testing.T, f *fixture, role ui.AccessRole, name string, pane ui.AccessInfo) ui.AccessInfo {
	t.Helper()
	for _, info := range f.tt.AccessAll() {
		if info.Role == role && info.Name == name && info.Bounds.X >= pane.Bounds.X {
			return info
		}
	}
	t.Fatalf("no %q in the contact pane; texts=%q", name, f.tt.Texts())
	return ui.AccessInfo{}
}

func TestContactDetailPutsTheAvatarBesideTheNameAndThePillBesideTheAddress(t *testing.T) {
	f := newFixture(t, fixtureOptions{contacts: sampleContacts(t)})
	f.loaded(t)
	f.clickOption(t, "Elena Example")
	f.tt.Frame()

	pane, ok := f.tt.AccessByRole(ui.RoleGroup, "Contact")
	if !ok {
		t.Fatalf("no contact pane; texts=%q", f.tt.Texts())
	}
	avatar := detailItem(t, f, ui.RoleImage, "Elena Example", pane)
	heading := detailItem(t, f, ui.RoleHeading, "Elena Example", pane)
	newMail := f.button(t, "New mail")
	if heading.Bounds.X < avatar.Bounds.X+avatar.Bounds.W {
		t.Errorf("heading at x=%v is not right of the avatar ending at x=%v", heading.Bounds.X, avatar.Bounds.X+avatar.Bounds.W)
	}
	avatarMid := avatar.Bounds.Y + avatar.Bounds.H/2
	if avatarMid < heading.Bounds.Y || avatarMid > heading.Bounds.Y+heading.Bounds.H {
		t.Errorf("heading at y=%v..%v is not on the avatar's band, centered at y=%v",
			heading.Bounds.Y, heading.Bounds.Y+heading.Bounds.H, avatarMid)
	}
	if newMail.Bounds.Y < avatar.Bounds.Y+avatar.Bounds.H {
		t.Errorf("New mail at y=%v is not below the avatar", newMail.Bounds.Y)
	}
	if d := newMail.Bounds.X - avatar.Bounds.X; d < -0.5 || d > 0.5 {
		t.Errorf("New mail at x=%v is not left aligned with the avatar at x=%v", newMail.Bounds.X, avatar.Bounds.X)
	}

	address := detailItem(t, f, ui.RoleText, "elena@example.test", pane)
	primary := detailItem(t, f, ui.RoleText, "Primary", pane)
	copies := f.buttonsNamed("Copy address")
	if len(copies) == 0 {
		t.Fatalf("no Copy address button in the contact pane; texts=%q", f.tt.Texts())
	}
	copyButton := copies[0]
	if gap := primary.Bounds.X - (address.Bounds.X + address.Bounds.W); gap < 0 || gap > 32 {
		t.Errorf("Primary is %vpx from the address, want it right beside it", gap)
	}
	if room := copyButton.Bounds.X - (primary.Bounds.X + primary.Bounds.W); room < 100 {
		t.Errorf("Primary leaves %vpx before the copy button, so it is pushed to the far edge", room)
	}
}

func TestCopyAddressWritesTheClipboardAndSaysSo(t *testing.T) {
	f := newFixture(t, fixtureOptions{contacts: sampleContacts(t)})
	f.loaded(t)
	f.clickOption(t, "Elena Example")
	f.tt.Frame()

	copies := f.buttonsNamed("Copy address")
	f.tt.ClickAt(copies[1].Bounds.Center())
	waitUntil(t, f.tt, func() bool { return f.tt.HasText("Email address copied") }, "the copied toast")
	if got := f.tt.Clipboard(); got != "elena.alt@example.test" {
		t.Errorf("clipboard = %q, want the second address", got)
	}
}

func TestCopyAddressReportsAClipboardFailure(t *testing.T) {
	f := newFixture(t, fixtureOptions{contacts: sampleContacts(t)})
	f.loaded(t)
	f.tt.FailClipboard(errors.New("clipboard refused"))
	f.tt.ClickAt(f.buttonsNamed("Copy address")[0].Bounds.Center())
	waitUntil(t, f.tt, func() bool { return f.tt.HasText("Couldn't copy the email address") }, "the error toast")
	if f.tt.HasText("Email address copied") {
		t.Error("a failed copy said it worked")
	}
	if f.tt.HasText("clipboard refused") {
		t.Error("the toast shows the raw error")
	}
}

func TestContactMenuOffersNewMailAndCopyOnly(t *testing.T) {
	f := newFixture(t, fixtureOptions{contacts: sampleContacts(t)})
	f.loaded(t)
	row, _ := option(f.tt, "Claire Example")
	f.tt.RightClickAt(row.Bounds.Center())
	if got, want := shownMenu(f.tt), []string{"New mail", "Copy email address"}; !slices.Equal(got, want) {
		t.Fatalf("menu = %q, want %q", got, want)
	}
	if err := chooseMenuItem(f.tt, "New mail"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.composed, []string{"claire@example.test"}) {
		t.Errorf("composed = %q, want the contact's address", f.composed)
	}

	row, _ = option(f.tt, "Elena Example")
	f.tt.RightClickAt(row.Bounds.Center())
	if err := chooseMenuItem(f.tt, "Copy email address"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, f.tt, func() bool { return f.tt.HasText("Email address copied") }, "the copied toast")
	if got := f.tt.Clipboard(); got != "elena@example.test" {
		t.Errorf("clipboard = %q, want the primary address, not the second", got)
	}
}

func TestContactMenuLeavesNewMailOutWithoutSendAccess(t *testing.T) {
	f := newFixture(t, fixtureOptions{
		caps: capabilities(domainaccount.MailActionReadContacts), contacts: sampleContacts(t),
	})
	f.loaded(t)
	row, _ := option(f.tt, "Claire Example")
	f.tt.RightClickAt(row.Bounds.Center())
	if got, want := shownMenu(f.tt), []string{"Copy email address"}; !slices.Equal(got, want) {
		t.Fatalf("menu = %q, want only %q (New mail is left out, not disabled)", got, want)
	}
}

func TestNewMailButtonAddressesThePrimaryAddress(t *testing.T) {
	f := newFixture(t, fixtureOptions{contacts: sampleContacts(t)})
	f.loaded(t)
	f.clickOption(t, "Elena Example")
	f.tt.Frame()
	f.clickButton(t, "New mail")
	if !slices.Equal(f.composed, []string{"elena@example.test"}) {
		t.Errorf("composed = %q, want the primary address", f.composed)
	}
}

func TestNewMailButtonIsDisabledWithAReasonWithoutSendAccess(t *testing.T) {
	f := newFixture(t, fixtureOptions{
		caps: capabilities(domainaccount.MailActionReadContacts), contacts: sampleContacts(t),
	})
	f.loaded(t)
	button := f.button(t, "New mail")
	if !button.Disabled || button.Description != "Sending mail is not available for this account." {
		t.Fatalf("New mail = %+v, want disabled with the reason", button)
	}
	f.tt.ClickAt(button.Bounds.Center())
	if len(f.composed) != 0 {
		t.Errorf("a disabled New mail composed %q", f.composed)
	}
}

func TestComposeWithoutSendAccessHandsNothingToMail(t *testing.T) {
	f := newFixture(t, fixtureOptions{
		caps: capabilities(domainaccount.MailActionReadContacts), contacts: sampleContacts(t),
	})
	f.loaded(t)
	f.view.compose("claire@example.test")
	if len(f.composed) != 0 {
		t.Errorf("compose without send access handed %q to Mail", f.composed)
	}
}

func TestCompactWindowShowsOnePaneWithBackToContacts(t *testing.T) {
	f := newFixture(t, fixtureOptions{contacts: sampleContacts(t), width: 640, height: 720})
	f.loaded(t)
	if _, ok := option(f.tt, "Claire Example"); !ok || f.tt.HasText("Email addresses") {
		t.Fatalf("the compact window does not show the list alone; texts=%q", f.tt.Texts())
	}
	f.button(t, "Sidebar toggle")

	f.clickOption(t, "Claire Example")
	f.tt.Frame()
	if !f.tt.HasText("Email addresses") {
		t.Fatalf("choosing a contact did not open it; texts=%q", f.tt.Texts())
	}
	if _, ok := option(f.tt, "Elena Example"); ok {
		t.Error("the list still shows beside the contact in a compact window")
	}
	f.button(t, "Sidebar toggle")
	f.clickButton(t, "Back to contacts")
	f.tt.Frame()
	if f.tt.HasText("Email addresses") {
		t.Error("Back to contacts left the contact open")
	}
	if _, ok := option(f.tt, "Elena Example"); !ok {
		t.Error("the list did not come back")
	}
}

func TestWideWindowShowsListAndContactTogether(t *testing.T) {
	f := newFixture(t, fixtureOptions{contacts: sampleContacts(t)})
	f.loaded(t)
	if !f.tt.HasText("Email addresses") {
		t.Fatal("the first contact is not open beside the list")
	}
	if _, ok := f.tt.AccessByRole(ui.RoleButton, "Back to contacts"); ok {
		t.Error("Back to contacts shows with both panes")
	}
}

// The split must leave the contact room for its longest line. Whatever the text
// size, an address is never wrapped narrower than it is in a roomy window, so a
// window that cannot hold both panes shows one.
func TestContactAddressStaysOnOneLineWhateverTheWindowAndTextSize(t *testing.T) {
	const address = "elena.alt@example.test"
	measure := func(t *testing.T, scale, width float32) float32 {
		f := newFixture(t, fixtureOptions{contacts: sampleContacts(t), width: width, height: 800, textScale: scale})
		f.loaded(t)
		f.clickOption(t, "Elena Example")
		f.tt.Frame()
		rect, ok := f.tt.Find(address)
		if !ok {
			t.Fatalf("scale %v width %v: the contact's address does not show; texts=%q", scale, width, f.tt.Texts())
		}
		if rect.X+rect.W > width {
			t.Errorf("scale %v width %v: the address runs past the window: %+v", scale, width, rect)
		}
		return rect.H
	}
	for _, scale := range []float32{1, 1.5} {
		roomy := measure(t, scale, 2200)
		for _, width := range []float32{640, 800, 900, 1000, 1152, 1280, 1440} {
			got := measure(t, scale, width)
			if got > roomy+1 {
				t.Errorf("scale %v width %v: the address wraps, %v px tall against %v px when it fits", scale, width, got, roomy)
			}
		}
	}
}

func TestFailedReadOffersARetryThatReadsAgain(t *testing.T) {
	f := newFixture(t, fixtureOptions{
		contacts: sampleContacts(t),
		prepare:  func(c *applicationtest.MailCache) { c.Fail("ListContacts", errors.New("cache offline")) },
	})
	f.loaded(t)
	if !f.tt.HasText("Couldn't load contacts") {
		t.Fatalf("no failure text; texts=%q", f.tt.Texts())
	}
	for _, text := range f.tt.Texts() {
		if strings.Contains(text, "cache offline") {
			t.Errorf("the failure shows the raw error: %q", text)
		}
	}
	f.cache.Fail("ListContacts", nil)
	f.clickButton(t, "Retry")
	waitUntil(t, f.tt, func() bool { return f.view.state == contactsReady }, "the retry")
	f.tt.Frame()
	if _, ok := option(f.tt, "Claire Example"); !ok {
		t.Errorf("the contacts did not show after Retry; texts=%q", f.tt.Texts())
	}
}

func TestFailedReadKeepsTheToggleInACompactWindow(t *testing.T) {
	f := newFixture(t, fixtureOptions{
		width: 640, height: 720,
		prepare: func(c *applicationtest.MailCache) { c.Fail("ListContacts", errors.New("cache offline")) },
	})
	f.loaded(t)
	f.button(t, "Sidebar toggle")
}

func TestCloseDropsALateLoadResult(t *testing.T) {
	gate := make(chan struct{})
	started := make(chan struct{}, 1)
	var mu sync.Mutex
	var posted []func()
	f := newFixture(t, fixtureOptions{
		contacts: sampleContacts(t),
		wrapCache: func(c *applicationtest.MailCache) appmail.MailCache {
			return &gatedCache{MailCache: c, gate: gate, started: started}
		},
		postUI: func(fn func()) {
			mu.Lock()
			defer mu.Unlock()
			posted = append(posted, fn)
		},
	})
	<-started
	f.view.Close()
	close(gate)
	deadline := time.Now().Add(3 * time.Second)
	for {
		mu.Lock()
		n := len(posted)
		mu.Unlock()
		if n > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the read never reported")
		}
		time.Sleep(5 * time.Millisecond)
	}
	mu.Lock()
	late := posted
	mu.Unlock()
	for _, fn := range late {
		fn()
	}
	if f.view.state != contactsLoading || len(f.view.contacts) != 0 {
		t.Errorf("a result after Close changed the view: state %v, %d contacts", f.view.state, len(f.view.contacts))
	}
}

func TestCloseDropsResultsWaitingForAWindow(t *testing.T) {
	f := newFixture(t, fixtureOptions{contacts: sampleContacts(t), noSidebar: true})
	f.view.Close()
	f.view.postUI(func() { f.view.state = contactsFailed })
	f.tt.Frame()
	if f.view.state == contactsFailed {
		t.Error("a result posted after Close ran")
	}
}

func TestEmptyAddressBookSaysSo(t *testing.T) {
	f := newFixture(t, fixtureOptions{})
	f.loaded(t)
	if !f.tt.HasText("No contacts") {
		t.Errorf("no empty text; texts=%q", f.tt.Texts())
	}
	f.button(t, "All contacts")
	for _, info := range f.tt.AccessAll() {
		if strings.HasPrefix(info.Name, "Jump to") {
			t.Errorf("an empty address book shows the jump index: %q", info.Name)
		}
	}
}

func TestViewWithoutASessionShowsAnEmptyAddressBook(t *testing.T) {
	f := newFixture(t, fixtureOptions{noWorkflow: true})
	f.tt.Frame()
	if f.view.state != contactsReady || !f.tt.HasText("No contacts") {
		t.Errorf("state %v, texts=%q", f.view.state, f.tt.Texts())
	}
}

func TestArrowKeysMoveTheSelection(t *testing.T) {
	f := newFixture(t, fixtureOptions{contacts: sampleContacts(t)})
	f.loaded(t)
	f.clickOption(t, "adam Example")
	f.tt.Key(0, ui.KeyDown)
	f.tt.Frame()
	if f.view.selectedID != "bob" {
		t.Errorf("selected after Down = %q, want bob", f.view.selectedID)
	}
	f.tt.Key(0, ui.KeyEnd)
	f.tt.Frame()
	if f.view.selectedID != "digits" {
		t.Errorf("selected after End = %q, want the last contact", f.view.selectedID)
	}
	f.tt.Key(0, ui.KeyHome)
	f.tt.Frame()
	if f.view.selectedID != "adam" {
		t.Errorf("selected after Home = %q, want the first", f.view.selectedID)
	}
}

func TestFollowAndNavigationContract(t *testing.T) {
	f := newFixture(t, fixtureOptions{contacts: sampleContacts(t)})
	if !f.view.CanNavigateAway() {
		t.Error("CanNavigateAway is false for a read-only view")
	}
}

func TestJumpIndexHighlightsTheLetterOfTheSelectedContact(t *testing.T) {
	f := newFixture(t, fixtureOptions{contacts: sampleContacts(t)})
	f.loaded(t)
	// The button's left edge is clear of its glyph.
	fill := func(letter string) color.RGBA {
		b := f.button(t, "Jump to "+letter).Bounds
		return f.tt.Image().RGBAAt(int(b.X)+2, int(b.Y+b.H/2))
	}
	plain := fill("Z")
	highlighted := func(want string) {
		t.Helper()
		for _, letter := range []string{"A", "B", "C", "E", "Z"} {
			if got := fill(letter) != plain; got != (letter == want) {
				t.Errorf("Jump to %s highlighted = %v, want only %s highlighted", letter, got, want)
			}
		}
	}

	f.clickOption(t, "Elena Example")
	f.tt.Frame()
	highlighted("E")
	f.clickOption(t, "Claire Example")
	f.tt.Frame()
	highlighted("C")
}

func TestLetterHeaderSitsOnTheListBackgroundWithoutABand(t *testing.T) {
	f := newFixture(t, fixtureOptions{contacts: sampleContacts(t)})
	f.loaded(t)
	first, ok := option(f.tt, "adam Example")
	if !ok {
		t.Fatalf("no row named adam Example; texts=%q", f.tt.Texts())
	}
	// The A header is the row above the first contact. Its right end is clear of
	// the letter, and the empty list below the last contact shows the list itself.
	x := int(first.Bounds.X + first.Bounds.W - 8)
	header := f.tt.Image().RGBAAt(x, int(first.Bounds.Y)-16)
	last, _ := option(f.tt, "1Password Team")
	empty := f.tt.Image().RGBAAt(x, int(last.Bounds.Y+last.Bounds.H)+60)
	if header != empty {
		t.Errorf("letter header pixel = %v, want the list background %v", header, empty)
	}
}
