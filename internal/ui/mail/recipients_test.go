package mail

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

type recipientsEnv struct {
	h  *mailTestHarness
	tt *ui.Tester
}

func person(name, address string) domainmail.RecipientEntry {
	return domainmail.RecipientEntry{Name: name, Address: address}
}

// people are n synthetic recipients named Person 01, Person 02 and so on.
func people(n int) []domainmail.RecipientEntry {
	out := make([]domainmail.RecipientEntry, n)
	for i := range out {
		out[i] = person(fmt.Sprintf("Person %02d", i+1), fmt.Sprintf("person%02d@example.test", i+1))
	}
	return out
}

func recipientsOf(to, cc, bcc []domainmail.RecipientEntry) domainmail.MessageRecipients {
	return domainmail.NewMessageRecipients(to, cc, bcc)
}

const recipientsSubject = "Quarterly plan"

// openRecipients opens one cached message that has the recipients.
func openRecipients(t *testing.T, caps domainaccount.Capabilities, rec domainmail.MessageRecipients, width, height float32) recipientsEnv {
	t.Helper()
	return openRecipientsWith(t, caps, rec, width, height, ui.TesterOptions{})
}

func openRecipientsWith(t *testing.T, caps domainaccount.Capabilities, rec domainmail.MessageRecipients, width, height float32, options ui.TesterOptions) recipientsEnv {
	t.Helper()
	h := newMailTestHarness(t, caps)
	m := makeTestMessage(h.inboxRef, "x1", "Ada Lin", "ada@example.test", recipientsSubject, "p", h.now.Add(-time.Hour),
		domainmail.ReadStateRead, domainshared.None[domainmail.FollowUpFlagStatus]())
	body := domainmail.NewMessageBody(domainmail.BodyTypeText, "Body for x1")
	h.cache.SeedMessageContent(m, domainshared.Some(domainmail.NewMessageContent(body, rec)))
	second := makeTestMessage(h.inboxRef, "x2", "Bob Roe", "bob@example.test", "Second plan", "p", h.now.Add(-2*time.Hour),
		domainmail.ReadStateRead, domainshared.None[domainmail.FollowUpFlagStatus]())
	h.cache.SeedMessageContent(second, domainshared.Some(domainmail.NewMessageContent(
		domainmail.NewMessageBody(domainmail.BodyTypeText, "Body for x2"), rec)))
	tt := newTester(t, h.renderShell, width, height, options)
	t.Cleanup(h.view.Close)
	h.waitSynced(t, tt)
	env := recipientsEnv{h: h, tt: tt}
	env.read(t, recipientsSubject, "Body for x1")
	return env
}

func (e recipientsEnv) read(t *testing.T, subject, body string) {
	t.Helper()
	if err := e.tt.Click(subject); err != nil {
		t.Fatalf("select %q: %v", subject, err)
	}
	waitMailUntil(t, e.tt, func() bool { return e.tt.HasText(body) }, "message "+subject+" opened")
}

func (e recipientsEnv) line(label string) (ui.AccessInfo, bool) {
	return e.tt.AccessByRole(ui.RoleGroup, label)
}

// within reports whether inner lies inside outer, with the ring of a name
// standing out of its box by a few pixels.
func within(outer, inner ui.Rect) bool {
	const slack = 4
	return inner.X >= outer.X-slack && inner.Y >= outer.Y-slack &&
		inner.X+inner.W <= outer.X+outer.W+slack && inner.Y+inner.H <= outer.Y+outer.H+slack
}

// names are the accessible names of the people on a line, in order.
func (e recipientsEnv) names(label string) []string { return namesOnLine(e.tt, label) }

func namesOnLine(tt *ui.Tester, label string) []string {
	group, ok := tt.AccessByRole(ui.RoleGroup, label)
	if !ok {
		return nil
	}
	var out []string
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleListItem && within(group.UnclippedBounds, info.UnclippedBounds) {
			out = append(out, info.Name)
		}
	}
	return out
}

func (e recipientsEnv) person(t *testing.T, name string) ui.AccessInfo {
	t.Helper()
	info, ok := e.tt.AccessByRole(ui.RoleListItem, name)
	if !ok {
		t.Fatalf("no recipient %q", name)
	}
	return info
}

func (e recipientsEnv) button(label string) (ui.AccessInfo, bool) {
	return e.tt.AccessByRole(ui.RoleButton, label)
}

// newPopoutHarnessWithRecipients is the pop-out harness whose first message, "r1",
// has the recipients.
func newPopoutHarnessWithRecipients(t *testing.T, rec domainmail.MessageRecipients) *popoutHarness {
	t.Helper()
	return newPopoutHarnessWith(t, func(h *mailTestHarness) (domainmail.Message, domainmail.MessageBody) {
		first := makeTestMessage(h.inboxRef, "r1", "Alice", "alice@example.test", "Original Topic", "Preview", h.now.Add(-1),
			domainmail.ReadStateRead, domainshared.None[domainmail.FollowUpFlagStatus]())
		body := domainmail.NewMessageBody(domainmail.BodyTypeText, "Hello first")
		// The cache keeps the first entry it is given for a message.
		h.cache.SeedMessageContent(first, domainshared.Some(domainmail.NewMessageContent(body, rec)))
		return first, body
	})
}

func TestReaderShowsToAndCcUnderTheSender(t *testing.T) {
	e := openRecipients(t, allMailCapabilities(), recipientsOf(people(2), people(1)[:1], nil), 1440, 900)
	if got, want := e.names("To"), []string{"Person 01, person01@example.test", "Person 02, person02@example.test"}; !slices.Equal(got, want) {
		t.Errorf("To = %q, want %q", got, want)
	}
	if got := e.names("Cc"); len(got) != 1 {
		t.Errorf("Cc = %q, want one name", got)
	}
	if _, ok := e.line("Bcc"); ok {
		t.Error("a Bcc line shows with nobody in Bcc")
	}
	to, _ := e.line("To")
	cc, _ := e.line("Cc")
	name, ok := e.tt.AccessByRole(ui.RoleText, "Ada Lin")
	if !ok || to.Bounds.Y < name.Bounds.Y+name.Bounds.H || cc.Bounds.Y < to.Bounds.Y+to.Bounds.H-1 {
		t.Errorf("lines are not stacked under the sender: sender %v, To %v, Cc %v", name.Bounds, to.Bounds, cc.Bounds)
	}
}

func TestReaderLeavesOutALineWithoutPeople(t *testing.T) {
	e := openRecipients(t, allMailCapabilities(), domainmail.MessageRecipients{}, 1440, 900)
	for _, label := range []string{"To", "Cc", "Bcc"} {
		if _, ok := e.line(label); ok {
			t.Errorf("a %s line shows with nobody on it", label)
		}
	}
	if e.tt.HasText("not shown") {
		t.Error("the reader says people are not shown when none are missing")
	}
}

func TestReaderShowsBccOnAMessageThatHasIt(t *testing.T) {
	e := openRecipients(t, allMailCapabilities(), recipientsOf(people(1), nil, people(2)[1:]), 1440, 900)
	if got := e.names("Bcc"); len(got) != 1 || !strings.HasPrefix(got[0], "Person 02") {
		t.Errorf("Bcc = %q", got)
	}
	if _, ok := e.line("Cc"); ok {
		t.Error("a Cc line shows with nobody in Cc")
	}
}

func TestALongLineShowsThreeNamesAndOpensToAll(t *testing.T) {
	e := openRecipients(t, allMailCapabilities(), recipientsOf(people(15), nil, nil), 1440, 900)
	if got := len(e.names("To")); got != 3 {
		t.Fatalf("a closed long line shows %d names, want 3", got)
	}
	if _, ok := e.button("and 12 more"); !ok {
		t.Fatalf("no \"and 12 more\"; texts %q", e.tt.Texts())
	}
	if err := e.tt.Click("and 12 more"); err != nil {
		t.Fatal(err)
	}
	if got := len(e.names("To")); got != 15 {
		t.Errorf("an opened line holds %d names, want 15", got)
	}
	less, ok := e.button("Show less")
	if !ok {
		t.Fatal("an opened line has no Show less")
	}
	last := e.person(t, "Person 15, person15@example.test")
	if less.UnclippedBounds.X < last.UnclippedBounds.X && less.UnclippedBounds.Y <= last.UnclippedBounds.Y {
		t.Errorf("Show less %v does not follow the last name %v", less.UnclippedBounds, last.UnclippedBounds)
	}
	if err := e.tt.Click("Show less"); err != nil {
		t.Fatal(err)
	}
	if got := len(e.names("To")); got != 3 {
		t.Errorf("a closed line holds %d names after Show less, want 3", got)
	}
}

func TestAnotherMessageStartsClosed(t *testing.T) {
	e := openRecipients(t, allMailCapabilities(), recipientsOf(people(15), nil, nil), 1440, 900)
	if err := e.tt.Click("and 12 more"); err != nil {
		t.Fatal(err)
	}
	e.read(t, "Second plan", "Body for x2")
	if got := len(e.names("To")); got != 3 {
		t.Errorf("another message shows %d names, want 3", got)
	}
	e.read(t, recipientsSubject, "Body for x1")
	if got := len(e.names("To")); got != 3 {
		t.Errorf("returning to the first message shows %d names, want it closed again", got)
	}
}

func TestEachLongLineOpensOnItsOwn(t *testing.T) {
	e := openRecipients(t, allMailCapabilities(), recipientsOf(people(8), people(8), nil), 1440, 900)
	buttons := e.tt.AccessAll()
	var more []ui.AccessInfo
	for _, info := range buttons {
		if info.Role == ui.RoleButton && info.Name == "and 5 more" {
			more = append(more, info)
		}
	}
	if len(more) != 2 {
		t.Fatalf("%d \"and 5 more\" buttons, want one for To and one for Cc", len(more))
	}
	e.tt.ClickAt(ui.Point{X: more[1].Bounds.X + 4, Y: more[1].Bounds.Y + 4})
	if len(e.names("To")) != 3 || len(e.names("Cc")) != 8 {
		t.Errorf("To holds %d and Cc holds %d names, want 3 and 8", len(e.names("To")), len(e.names("Cc")))
	}
}

func TestUnlistedPeopleAreSaidEvenWithShortOrEmptyLists(t *testing.T) {
	short, err := domainmail.RestoreMessageRecipients([]domainmail.RecipientEntry{person("Ada", "ada@example.test")}, nil, nil, 2)
	if err != nil {
		t.Fatal(err)
	}
	e := openRecipients(t, allMailCapabilities(), short, 1440, 900)
	if !e.tt.HasExactText("2 recipients not shown") {
		t.Errorf("a short list says nothing about the 2 not shown; texts %q", e.tt.Texts())
	}
	empty, err := domainmail.RestoreMessageRecipients(nil, nil, nil, 1)
	if err != nil {
		t.Fatal(err)
	}
	e = openRecipients(t, allMailCapabilities(), empty, 1440, 900)
	if !e.tt.HasExactText("1 recipient not shown") {
		t.Errorf("an empty list says nothing about the one not shown; texts %q", e.tt.Texts())
	}
	if _, ok := e.line("To"); ok {
		t.Error("an empty To still shows a line")
	}
}

func TestANameThatLooksLikeAnAddressShowsTheRealOne(t *testing.T) {
	e := openRecipients(t, allMailCapabilities(), recipientsOf([]domainmail.RecipientEntry{
		person("boss@corp.test", "attacker@example.test"),
		person("Real@Example.test", "real@example.test"),
		person("", "only@example.test"),
		person("Jordan Reyes", ""),
		person("Ada Lin", "ada.lin@example.test"),
	}, nil, nil), 1440, 900)
	e.tt.Click("and 2 more")
	want := []string{
		"attacker@example.test",
		"Real@Example.test, real@example.test",
		"only@example.test",
		"Jordan Reyes, No email address",
		"Ada Lin, ada.lin@example.test",
	}
	if got := e.names("To"); !slices.Equal(got, want) {
		t.Errorf("names = %q, want %q", got, want)
	}
	if e.tt.HasText("boss@corp.test") {
		t.Error("the lookalike name is on screen")
	}
}

func TestANameEqualToItsAddressShowsOnce(t *testing.T) {
	e := openRecipients(t, allMailCapabilities(), recipientsOf([]domainmail.RecipientEntry{
		person("same@example.test", "same@example.test"),
	}, nil, nil), 1440, 900)
	if got := e.names("To"); !slices.Equal(got, []string{"same@example.test"}) {
		t.Errorf("names = %q, want the address once", got)
	}
}

func TestAddressTooltipOnHoverAndFocus(t *testing.T) {
	e := openRecipients(t, allMailCapabilities(), recipientsOf([]domainmail.RecipientEntry{
		person("Ada Lin", "ada.lin@example.test"), person("Jordan Reyes", ""),
	}, nil, nil), 1440, 900)
	ada := e.person(t, "Ada Lin, ada.lin@example.test")
	if ada.Description != "ada.lin@example.test" {
		t.Errorf("tooltip = %q, want the address and nothing else", ada.Description)
	}
	if err := e.tt.Hover("Ada Lin, ada.lin@example.test"); err != nil {
		t.Fatal(err)
	}
	e.tt.Advance(time.Second)
	if !e.tt.HasExactText("ada.lin@example.test") {
		t.Errorf("hovering shows no address tooltip; texts %q", e.tt.Texts())
	}
	e.tt.MoveTo(ui.Point{X: 5, Y: 5})
	e.tt.Advance(time.Second)
	if err := e.tt.Focus("Jordan Reyes, No email address"); err != nil {
		t.Fatal(err)
	}
	e.tt.Advance(50 * time.Millisecond)
	if !e.tt.HasExactText("No email address") {
		t.Errorf("focusing a name without an address shows no tooltip; texts %q", e.tt.Texts())
	}
}

func TestRecipientMenuByMouseAndKeyboard(t *testing.T) {
	rec := recipientsOf([]domainmail.RecipientEntry{person("Ada Lin", "ada.lin@example.test")}, nil, nil)
	for name, open := range map[string]func(e recipientsEnv){
		"right click": func(e recipientsEnv) {
			if err := e.tt.RightClick("Ada Lin, ada.lin@example.test"); err != nil {
				t.Fatal(err)
			}
		},
		"menu key": func(e recipientsEnv) {
			e.tt.Focus("Ada Lin, ada.lin@example.test")
			e.tt.Key(0, ui.KeyContextMenu)
		},
		"shift f10": func(e recipientsEnv) {
			e.tt.Focus("Ada Lin, ada.lin@example.test")
			e.tt.Key(ui.Shift, ui.KeyF10)
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := openRecipients(t, allMailCapabilities(), rec, 1440, 900)
			open(e)
			var labels []string
			for _, entry := range menuEntries(e.tt) {
				labels = append(labels, entry.Name)
			}
			if want := []string{"New mail", "Copy email address"}; !slices.Equal(labels, want) {
				t.Errorf("menu = %q, want %q", labels, want)
			}
		})
	}
}

func TestRecipientMenuLeavesOutNewMailWhenTheAccountCannotSend(t *testing.T) {
	e := openRecipients(t, sendlessCapabilities(), recipientsOf([]domainmail.RecipientEntry{person("Ada Lin", "ada.lin@example.test")}, nil, nil), 1440, 900)
	if err := e.tt.RightClick("Ada Lin, ada.lin@example.test"); err != nil {
		t.Fatal(err)
	}
	var labels []string
	for _, entry := range menuEntries(e.tt) {
		labels = append(labels, entry.Name)
	}
	if want := []string{"Copy email address"}; !slices.Equal(labels, want) {
		t.Errorf("menu = %q, want %q", labels, want)
	}
}

func TestANameWithoutAnAddressHasNoMenu(t *testing.T) {
	e := openRecipients(t, allMailCapabilities(), recipientsOf([]domainmail.RecipientEntry{person("Jordan Reyes", "")}, nil, nil), 1440, 900)
	if err := e.tt.RightClick("Jordan Reyes, No email address"); err != nil {
		t.Fatal(err)
	}
	if got := menuEntries(e.tt); len(got) != 0 {
		t.Errorf("a name without an address opened a menu: %v", got)
	}
}

func TestCopyEmailAddressPutsOnlyTheAddressOnTheClipboard(t *testing.T) {
	e := openRecipients(t, allMailCapabilities(), recipientsOf([]domainmail.RecipientEntry{person("Ada Lin", "ada.lin@example.test")}, nil, nil), 1440, 900)
	if err := e.tt.RightClick("Ada Lin, ada.lin@example.test"); err != nil {
		t.Fatal(err)
	}
	if err := e.tt.Click("Copy email address"); err != nil {
		t.Fatal(err)
	}
	if got := e.tt.Clipboard(); got != "ada.lin@example.test" {
		t.Errorf("clipboard = %q", got)
	}
}

func TestNewMailFromANameOpensAMessageToIt(t *testing.T) {
	e := openRecipients(t, allMailCapabilities(), recipientsOf([]domainmail.RecipientEntry{person("Ada Lin", "ada.lin@example.test")}, nil, nil), 1440, 900)
	if err := e.tt.RightClick("Ada Lin, ada.lin@example.test"); err != nil {
		t.Fatal(err)
	}
	if err := e.tt.Click("New mail"); err != nil {
		t.Fatal(err)
	}
	waitMailUntil(t, e.tt, func() bool { return e.h.view.composer != nil }, "composer")
	if got := e.h.view.composer.to.Peek(); got != "ada.lin@example.test" {
		t.Errorf("To = %q", got)
	}
}

func TestNewMailFromANameKeepsAMessageBeingWritten(t *testing.T) {
	h := newPopoutHarnessWithRecipients(t, recipientsOf([]domainmail.RecipientEntry{person("Ada Lin", "ada.lin@example.test")}, nil, nil))
	h.read(t, firstRow, "r1")
	click(t, h.tt, "Pop out")
	win := h.host.only()
	h.view.commit(func() { h.view.openNewComposerTo("keep@example.test") })
	composer := h.view.composer
	if composer == nil {
		t.Fatal("no message being written")
	}
	composer.body.Set("Words I wrote")
	if err := win.tester().RightClick("Ada Lin, ada.lin@example.test"); err != nil {
		t.Fatal(err)
	}
	if err := win.tester().Click("New mail"); err != nil {
		t.Fatal(err)
	}
	if h.view.composer != composer || composer.to.Peek() != "keep@example.test" || composer.body.Peek() != "Words I wrote" {
		t.Errorf("the message being written changed: to %q, body %q", composer.to.Peek(), composer.body.Peek())
	}
	if h.view.pendingComposeTo != "" {
		t.Error("the request stayed pending and would open later")
	}
}

func TestEachLineIsOneTabStopAndArrowsMoveBetweenNames(t *testing.T) {
	cc := []domainmail.RecipientEntry{person("Cora Vale", "cora@example.test"), person("Dan Wu", "dan@example.test")}
	e := openRecipients(t, allMailCapabilities(), recipientsOf(people(5), cc, nil), 1440, 900)
	first := "Person 01, person01@example.test"
	second := "Person 02, person02@example.test"
	third := "Person 03, person03@example.test"
	count := "and 2 more"
	ccFirst := "Cora Vale, cora@example.test"
	if err := e.tt.Focus(first); err != nil {
		t.Fatal(err)
	}
	e.tt.Key(0, ui.KeyRight)
	if !e.tt.Focused(second) {
		t.Fatal("Right does not move to the next name")
	}
	e.tt.Key(0, ui.KeyLeft)
	if !e.tt.Focused(first) {
		t.Fatal("Left does not move back")
	}
	e.tt.Key(0, ui.KeyEnd)
	if !e.tt.Focused(count) {
		t.Fatal("End does not reach the last stop of the line")
	}
	e.tt.Key(0, ui.KeyHome)
	if !e.tt.Focused(first) {
		t.Fatal("Home does not reach the first name")
	}
	e.tt.Key(0, ui.KeyRight)
	e.tt.Key(0, ui.KeyRight)
	if !e.tt.Focused(third) {
		t.Fatal("Right twice does not reach the third name")
	}
	// One Tab leaves the whole To line for the Cc line, whatever name was focused.
	e.tt.Key(0, ui.KeyTab)
	for _, stayed := range []string{first, second, third, count} {
		if e.tt.Focused(stayed) {
			t.Fatalf("Tab stayed on the To line at %q", stayed)
		}
	}
	if !e.tt.Focused(ccFirst) {
		t.Fatal("Tab does not reach the first name of the Cc line")
	}
}

func TestEnterOnTheCountOpensTheLineFromTheKeyboard(t *testing.T) {
	e := openRecipients(t, allMailCapabilities(), recipientsOf(people(6), nil, nil), 1440, 900)
	if err := e.tt.Focus("and 3 more"); err != nil {
		t.Fatal(err)
	}
	e.tt.Key(0, ui.KeyEnter)
	if got := len(e.names("To")); got != 6 {
		t.Fatalf("Enter opened %d names, want 6", got)
	}
	if !e.tt.Focused("Show less") {
		t.Error("the focus left the button that opened the line")
	}
}

func TestLinesAreGroupedForScreenReaders(t *testing.T) {
	e := openRecipients(t, allMailCapabilities(), recipientsOf(people(2), people(1), people(3)[2:]), 1440, 900)
	for _, label := range []string{"To", "Cc", "Bcc"} {
		if _, ok := e.line(label); !ok {
			t.Errorf("no group named %q", label)
		}
	}
	for _, info := range e.tt.AccessAll() {
		if info.Role == ui.RoleListItem && strings.HasPrefix(info.Name, "Person") && !strings.Contains(info.Name, "@example.test") {
			t.Errorf("%q has no address in its name", info.Name)
		}
		if info.Role == ui.RoleText && info.Name == "," {
			t.Error("a comma is read as text")
		}
	}
}

func TestSenderNameLosesControlAndDirectionCharacters(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	raw := "Ada\u202eLin\u2066\r\nRoe"
	m := makeTestMessage(h.inboxRef, "x1", raw, "ada@example.test", recipientsSubject, "p", h.now.Add(-time.Hour),
		domainmail.ReadStateRead, domainshared.None[domainmail.FollowUpFlagStatus]())
	h.cache.SeedMessageContent(m, domainshared.Some(domainmail.NewMessageContent(
		domainmail.NewMessageBody(domainmail.BodyTypeText, "Body for x1"), domainmail.MessageRecipients{})))
	tt := newTester(t, h.renderShell, 1440, 900)
	t.Cleanup(h.view.Close)
	h.waitSynced(t, tt)
	if !tt.HasText("Ada Lin Roe") {
		t.Errorf("the list does not show the cleaned name; texts %q", tt.Texts())
	}
	if err := tt.Click(recipientsSubject); err != nil {
		t.Fatal(err)
	}
	waitMailUntil(t, tt, func() bool { return tt.HasText("Body for x1") }, "opened")
	for _, text := range tt.Texts() {
		if strings.ContainsAny(text, "\u202e\u2066\r\n") {
			t.Errorf("text %q holds a control or direction character", text)
		}
	}
	from, _ := m.Metadata().Origin().From().Get()
	if name, _ := from.DisplayName().Get(); name != raw {
		t.Error("the domain lost the raw name")
	}
}

func TestPoppedOutReaderShowsTheSameLines(t *testing.T) {
	h := newPopoutHarnessWithRecipients(t, recipientsOf(people(5), people(1), nil))
	h.read(t, firstRow, "r1")
	click(t, h.tt, "Pop out")
	win := h.host.only()
	if got := namesOnLine(win.tester(), "To"); len(got) != 3 {
		t.Errorf("the reader window's To line has %d names, want 3; texts %q", len(got), win.tester().Texts())
	}
	if got := namesOnLine(win.tester(), "Cc"); len(got) != 1 {
		t.Errorf("the reader window's Cc line has %d names, want 1", len(got))
	}
	if err := win.tester().Click("and 2 more"); err != nil {
		t.Fatal(err)
	}
	if got := namesOnLine(win.tester(), "To"); len(got) != 5 {
		t.Errorf("the opened To line has %d names, want 5", len(got))
	}
}

func TestOpenedSearchHitShowsItsRecipients(t *testing.T) {
	h := newServerHitHarness(t)
	h.provider.Recipients = recipientsOf(people(2), nil, nil)
	h.openServerHit(t)
	if _, ok := h.tt.AccessByRole(ui.RoleGroup, "To"); !ok {
		t.Errorf("an opened server result has no To line; texts %q", h.tt.Texts())
	}
}
