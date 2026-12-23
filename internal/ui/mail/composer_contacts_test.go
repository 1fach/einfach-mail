package mail

import (
	"errors"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/ui"

	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

func capabilitiesWithContacts() domainaccount.Capabilities {
	var actions []domainaccount.MailAction
	for a := domainaccount.MailActionSetReadState; a <= domainaccount.MailActionMoveFolder; a++ {
		actions = append(actions, a)
	}
	actions = append(actions, domainaccount.MailActionReadContacts)
	return domainaccount.NewCapabilities(
		domainaccount.NewMailCapabilities(actions...),
		domainaccount.ViewOnlyCalendarCapabilities(),
	).WithWritePermissionReview()
}

func syntheticContacts(t *testing.T) []domainmail.Contact {
	t.Helper()
	build := func(id, name string, addresses ...string) domainmail.Contact {
		list := make([]domainmail.Recipient, 0, len(addresses))
		for _, address := range addresses {
			recipient, err := domainmail.ParseRecipient(address)
			if err != nil {
				t.Fatalf("synthetic address %q: %v", address, err)
			}
			list = append(list, recipient)
		}
		contact, err := domainmail.NewContact(id, name, list)
		if err != nil {
			t.Fatalf("synthetic contact %q: %v", id, err)
		}
		return contact
	}
	return []domainmail.Contact{
		build("c1", "Claire Example", "claire@example.test"),
		build("c2", "David Example", "david@example.test"),
		build("c3", "Elena Example", "elena@example.test", "elena.alt@example.test"),
	}
}

func openContactsHarness(t *testing.T, contacts []domainmail.Contact) (*mailTestHarness, *ui.Tester) {
	t.Helper()
	h := newMailTestHarness(t, capabilitiesWithContacts())
	h.provider.Contacts = contacts
	tt := newTester(t, h.renderShell, 1280, 800)
	t.Cleanup(h.view.Close)
	h.waitSynced(t, tt)
	return h, tt
}

func TestNewMessageSuggestsContactsAndChoosingFillsTheAddress(t *testing.T) {
	h, tt := openContactsHarness(t, syntheticContacts(t))
	if err := tt.Click("New mail"); err != nil {
		t.Fatalf("open composer: %v", err)
	}
	if err := tt.Click("To"); err != nil {
		t.Fatalf("focus To: %v", err)
	}
	if tt.HasText("Claire Example") {
		t.Fatalf("an empty To must not list contacts; texts=%q", tt.Texts())
	}
	if err := tt.Click("Subject"); err != nil {
		t.Fatalf("an empty To field covered the Subject field: %v", err)
	}
	if err := tt.Click("To"); err != nil {
		t.Fatal(err)
	}
	tt.Type("ele")
	for _, want := range []string{"Elena Example", "elena@example.test", "elena.alt@example.test"} {
		if !tt.HasText(want) {
			t.Fatalf("suggestions missing %q; texts=%q", want, tt.Texts())
		}
	}
	if tt.HasText("Claire Example") {
		t.Fatal("a contact that does not match was suggested")
	}
	if err := tt.Click("elena.alt@example.test"); err != nil {
		t.Fatalf("choose a suggestion: %v", err)
	}
	if got := h.view.composer.to.Peek(); got != "elena.alt@example.test" {
		t.Fatalf("To = %q after choosing", got)
	}
}

func TestNewMessageKeepsAnAddressThatIsNoContact(t *testing.T) {
	h, tt := openContactsHarness(t, syntheticContacts(t))
	if err := tt.Click("New mail"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("To"); err != nil {
		t.Fatal(err)
	}
	tt.Type("someone@other.test")
	if got := h.view.composer.to.Peek(); got != "someone@other.test" {
		t.Fatalf("To = %q, want the typed address", got)
	}
}

func TestForwardSuggestsForTheRecipientBeingTyped(t *testing.T) {
	h := newMailTestHarness(t, capabilitiesWithContacts())
	h.provider.Contacts = syntheticContacts(t)
	msg := makeTestMessage(h.inboxRef, "r1", "Alice", "alice@example.test", "Original Topic", "Preview", h.now.Add(-1), domainmail.ReadStateRead, domainshared.None[domainmail.FollowUpFlagStatus]())
	h.cache.SeedMessage(msg, domainshared.Some(domainmail.NewMessageBody(domainmail.BodyTypeText, "Hello")))
	tt := newTester(t, h.renderShell, 1280, 800)
	t.Cleanup(h.view.Close)
	h.waitSynced(t, tt)
	if err := tt.Click("Alice <alice@example.test>. Original Topic"); err != nil {
		t.Fatalf("select message: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return tt.HasText("Forward") }, "reader ready")
	if err := tt.Click("Forward"); err != nil {
		t.Fatalf("open Forward composer: %v", err)
	}
	h.view.composer.to.Set("claire@example.test, ")
	tt.Frame()
	if err := tt.Click("Forward to"); err != nil {
		t.Fatal(err)
	}
	tt.Key(ui.Ctrl, ui.KeyEnd)
	tt.Type("dav")
	if !tt.HasText("David Example") {
		t.Fatalf("no suggestion for the token being typed; texts=%q", tt.Texts())
	}
	if err := tt.Click("David Example"); err != nil {
		t.Fatalf("choose a suggestion: %v", err)
	}
	if got := h.view.composer.to.Peek(); got != "claire@example.test, david@example.test" {
		t.Fatalf("Forward to = %q, want the earlier recipient kept", got)
	}
}

func TestComposersExplainDeniedContactsWithoutBlockingASend(t *testing.T) {
	h := newMailTestHarness(t, capabilitiesWithContacts())
	h.provider.ContactsFn = func() ([]domainmail.Contact, error) { return nil, appshared.ErrAccessDenied }
	var sent atomic.Int32
	h.provider.SendFn = func() error { sent.Add(1); return nil }
	tt := newTester(t, h.renderShell, 1280, 800)
	t.Cleanup(h.view.Close)
	h.waitSynced(t, tt)

	if err := tt.Click("New mail"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("Contacts.Read") || !tt.HasText("Review permissions in Accounts") {
		t.Fatalf("a denied contacts read must be explained; texts=%q", tt.Texts())
	}
	for label, text := range map[string]string{"To": "to@example.test", "Subject": "Hello", "Plain-text message": "Body"} {
		if err := tt.Click(label); err != nil {
			t.Fatalf("focus %s: %v", label, err)
		}
		tt.Type(text)
	}
	if err := tt.Click("Send"); err != nil {
		t.Fatal(err)
	}
	waitMailUntil(t, tt, func() bool { return sent.Load() == 1 }, "a send with denied contacts")
}

func TestComposersStayQuietWhenContactsAreFine(t *testing.T) {
	for name, tc := range map[string]struct {
		contacts func() ([]domainmail.Contact, error)
		seed     bool
		denied   bool
	}{
		"empty address book":   {contacts: func() ([]domainmail.Contact, error) { return nil, nil }},
		"failed read":          {contacts: func() ([]domainmail.Contact, error) { return nil, errors.New("synthetic failure") }},
		"denied but have some": {contacts: func() ([]domainmail.Contact, error) { return nil, appshared.ErrAccessDenied }, seed: true, denied: true},
	} {
		t.Run(name, func(t *testing.T) {
			h := newMailTestHarness(t, capabilitiesWithContacts())
			if tc.seed {
				h.cache.SeedContacts(syntheticContacts(t)...)
			}
			h.provider.ContactsFn = tc.contacts
			tt := newTester(t, h.renderShell, 1280, 800)
			t.Cleanup(h.view.Close)
			h.waitSynced(t, tt)
			if err := tt.Click("New mail"); err != nil {
				t.Fatal(err)
			}
			if tt.HasText("Contacts.Read") {
				t.Fatalf("no notice expected; texts=%q", tt.Texts())
			}
		})
	}
}

func TestComposerWithoutTheContactsCapabilityShowsNoNoticeAndNoSuggestions(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	h.provider.ContactsFn = func() ([]domainmail.Contact, error) { return nil, appshared.ErrAccessDenied }
	tt := newTester(t, h.renderShell, 1280, 800)
	t.Cleanup(h.view.Close)
	h.waitSynced(t, tt)
	if err := tt.Click("New mail"); err != nil {
		t.Fatal(err)
	}
	if tt.HasText("Contacts.Read") {
		t.Fatal("an account that cannot read contacts needs no notice")
	}
	if h.provider.Count("ListContacts") != 0 {
		t.Fatal("contacts were read without the capability")
	}
}

func TestComposerFieldsTakeTypingAtOnce(t *testing.T) {
	h, tt := openContactsHarness(t, syntheticContacts(t))
	if err := tt.Click("New mail"); err != nil {
		t.Fatal(err)
	}
	tt.Type("first@example.test")
	if got := h.view.composer.to.Peek(); got != "first@example.test" {
		t.Fatalf("New message To = %q, want the address typed without a click", got)
	}
}

func TestForwardFieldTakesTypingAtOnce(t *testing.T) {
	h := newMailTestHarness(t, capabilitiesWithContacts())
	msg := makeTestMessage(h.inboxRef, "r1", "Alice", "alice@example.test", "Original Topic", "Preview", h.now.Add(-1), domainmail.ReadStateRead, domainshared.None[domainmail.FollowUpFlagStatus]())
	h.cache.SeedMessage(msg, domainshared.Some(domainmail.NewMessageBody(domainmail.BodyTypeText, "Hello")))
	tt := newTester(t, h.renderShell, 1280, 800)
	t.Cleanup(h.view.Close)
	h.waitSynced(t, tt)
	if err := tt.Click("Alice <alice@example.test>. Original Topic"); err != nil {
		t.Fatal(err)
	}
	waitMailUntil(t, tt, func() bool { return tt.HasText("Forward") }, "reader ready")
	if err := tt.Click("Forward"); err != nil {
		t.Fatal(err)
	}
	tt.Type("first@example.test")
	if got := h.view.composer.to.Peek(); got != "first@example.test" {
		t.Fatalf("Forward to = %q, want the address typed without a click", got)
	}
}

func TestForwardComposerExplainsDeniedContacts(t *testing.T) {
	h := newMailTestHarness(t, capabilitiesWithContacts())
	h.provider.ContactsFn = func() ([]domainmail.Contact, error) { return nil, appshared.ErrAccessDenied }
	msg := makeTestMessage(h.inboxRef, "r1", "Alice", "alice@example.test", "Original Topic", "Preview", h.now.Add(-1), domainmail.ReadStateRead, domainshared.None[domainmail.FollowUpFlagStatus]())
	h.cache.SeedMessage(msg, domainshared.Some(domainmail.NewMessageBody(domainmail.BodyTypeText, "Hello")))
	tt := newTester(t, h.renderShell, 1280, 800)
	t.Cleanup(h.view.Close)
	h.waitSynced(t, tt)
	if err := tt.Click("Alice <alice@example.test>. Original Topic"); err != nil {
		t.Fatal(err)
	}
	waitMailUntil(t, tt, func() bool { return tt.HasText("Forward") }, "reader ready")
	if err := tt.Click("Forward"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("Contacts.Read") || !tt.HasText("Review permissions in Accounts") {
		t.Fatalf("the Forward composer must explain denied contacts; texts=%q", tt.Texts())
	}
}

func TestRecipientFieldIsDisabledWhileAMessageIsSending(t *testing.T) {
	h := newMailTestHarness(t, capabilitiesWithContacts())
	gate := make(chan struct{})
	t.Cleanup(func() { close(gate) })
	h.provider.SendFn = func() error { <-gate; return nil }
	tt := newTester(t, h.renderShell, 1280, 800)
	t.Cleanup(h.view.Close)
	h.waitSynced(t, tt)
	if err := tt.Click("New mail"); err != nil {
		t.Fatal(err)
	}
	for label, text := range map[string]string{"To": "to@example.test", "Subject": "Hello", "Plain-text message": "Body"} {
		if err := tt.Click(label); err != nil {
			t.Fatalf("focus %s: %v", label, err)
		}
		tt.Type(text)
	}
	if info, ok := tt.AccessByRole(ui.RoleComboBox, "To"); !ok || info.Disabled {
		t.Fatalf("the To field should be enabled before sending: %+v, found %v", info, ok)
	}
	if err := tt.Click("Send"); err != nil {
		t.Fatal(err)
	}
	waitMailUntil(t, tt, func() bool {
		info, ok := tt.AccessByRole(ui.RoleComboBox, "To")
		return ok && info.Disabled
	}, "the To field to be disabled while sending")
}

func TestAFailedSyncKeepsTheDeniedContactsNotice(t *testing.T) {
	h := newMailTestHarness(t, capabilitiesWithContacts())
	h.provider.ContactsFn = func() ([]domainmail.Contact, error) { return nil, appshared.ErrAccessDenied }
	tt := newTester(t, h.renderShell, 1280, 800)
	t.Cleanup(h.view.Close)
	h.waitSynced(t, tt)

	h.provider.ContactsFn = func() ([]domainmail.Contact, error) { return nil, appshared.ErrSignInRequired }
	h.view.Refresh()
	waitMailUntil(t, tt, func() bool { return h.view.syncStatus == syncFailed && !h.view.syncTaskActive }, "the second sync to fail")
	if err := tt.Click("New mail"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("Contacts.Read") {
		t.Fatalf("a sync that never reached the contacts must keep the earlier notice; texts=%q", tt.Texts())
	}
}

// A New mail button is disabled while a sync runs, so the cached contacts are
// asserted on the state a composer opened right after the sync would read.
func TestCachedContactsSuggestRightAfterTheCacheLoadWhileTheSyncStillRuns(t *testing.T) {
	h := newMailTestHarness(t, capabilitiesWithContacts())
	h.cache.SeedContacts(syntheticContacts(t)...)
	gate := make(chan struct{})
	t.Cleanup(func() { close(gate) })
	h.provider.ContactsFn = func() ([]domainmail.Contact, error) { <-gate; return nil, nil }
	tt := newTester(t, h.renderShell, 1280, 800)
	t.Cleanup(h.view.Close)
	h.view.commit(h.view.loadCacheAndSync)
	waitMailUntil(t, tt, func() bool {
		return h.view.syncStatus == syncSyncing && h.view.listState == listReady
	}, "the cached mail to show while the sync runs")
	if got := len(h.view.contactSuggestions); got != 4 {
		t.Fatalf("suggestions = %d right after the cache load, want the 4 addresses of the cached contacts", got)
	}
}
