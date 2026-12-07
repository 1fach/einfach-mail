package mail_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
)

func syntheticContact(t *testing.T, id, name, address string) domainmail.Contact {
	t.Helper()
	recipient, err := domainmail.ParseRecipient(address)
	if err != nil {
		t.Fatalf("synthetic address %q: %v", address, err)
	}
	contact, err := domainmail.NewContact(id, name, []domainmail.Recipient{recipient})
	if err != nil {
		t.Fatalf("synthetic contact %q: %v", id, err)
	}
	return contact
}

func contactIDs(contacts []domainmail.Contact) string {
	ids := ""
	for _, contact := range contacts {
		ids += contact.ID() + ","
	}
	return ids
}

func TestListContactsReadsTheCacheOnly(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t)
	f.cache.SeedContacts(syntheticContact(t, "id-1", "Claire Example", "claire@example.test"), syntheticContact(t, "id-2", "", "david@example.test"))

	got, err := f.workflow.ListContacts(context.Background())
	if err != nil || contactIDs(got) != "id-1,id-2," {
		t.Fatalf("ListContacts() = %v, %v", got, err)
	}
	if f.provider.Count("ListContacts") != 0 {
		t.Fatal("reading the contacts must not call the provider")
	}
	f.cache.Fail("ListContacts", appshared.ErrCacheUnavailable)
	if _, err := f.workflow.ListContacts(context.Background()); !errors.Is(err, appshared.ErrCacheUnavailable) {
		t.Fatalf("error = %v, want the cache failure", err)
	}
}

func TestSynchronizeAccountCachesTheContactsInProviderOrder(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t)
	f.provider.Contacts = []domainmail.Contact{
		syntheticContact(t, "id-2", "Zeta Example", "zeta@example.test"),
		syntheticContact(t, "id-1", "Alpha Example", "alpha@example.test"),
	}

	report, err := f.workflow.SynchronizeAccount(context.Background(), syncStart, nil)
	if err != nil || report.ContactsAccessDenied || report.ContactsSyncFailed {
		t.Fatalf("SynchronizeAccount() = %v, %v", report, err)
	}
	if got := contactIDs(f.cache.Contacts()); got != "id-2,id-1," {
		t.Fatalf("cached contacts = %q", got)
	}
}

func TestSynchronizeAccountReplacesStaleContactsWithAnEmptySnapshot(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t)
	f.cache.SeedContacts(syntheticContact(t, "old", "Old Example", "old@example.test"))
	if _, err := f.workflow.SynchronizeAccount(context.Background(), syncStart, nil); err != nil {
		t.Fatal(err)
	}
	if got := f.cache.Contacts(); len(got) != 0 {
		t.Fatalf("a successful empty read must clear the contacts, got %d", len(got))
	}
}

func TestSynchronizeAccountSkipsContactsWithoutTheCapability(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t)
	f.provider.Capabilities = domainaccount.NewMailCapabilities(domainaccount.MailActionSetReadState)
	f.cache.SeedContacts(syntheticContact(t, "old", "Old Example", "old@example.test"))

	report, err := f.workflow.SynchronizeAccount(context.Background(), syncStart, nil)
	if err != nil || report.ContactsAccessDenied || report.ContactsSyncFailed {
		t.Fatalf("SynchronizeAccount() = %v, %v", report, err)
	}
	if f.provider.Count("ListContacts") != 0 || f.cache.Count("ReplaceContacts") != 0 || f.cache.Count("ListContacts") != 0 {
		t.Fatal("an account without the capability must not touch contacts")
	}
	if got := contactIDs(f.cache.Contacts()); got != "old," {
		t.Fatalf("cached contacts = %q, want them kept", got)
	}
}

func TestSynchronizeAccountKeepsContactsItCannotRead(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		err        error
		wantDenied bool
		wantFailed bool
	}{
		"access denied":       {appshared.ErrAccessDenied, true, false},
		"wrapped denied":      {fmt.Errorf("read contacts: %w", appshared.ErrAccessDenied), true, false},
		"unsupported":         {appshared.ErrUnsupportedOperation, false, true},
		"service unavailable": {appshared.ErrServiceUnavailable, false, true},
		"other":               {errors.New("synthetic failure"), false, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newMailFixture(t)
			f.cache.SeedContacts(syntheticContact(t, "old", "Old Example", "old@example.test"))
			f.provider.ContactsFn = func() ([]domainmail.Contact, error) { return nil, tc.err }

			report, err := f.workflow.SynchronizeAccount(context.Background(), syncStart, nil)
			if err != nil {
				t.Fatalf("a contacts failure must not fail the mail sync: %v", err)
			}
			if report.ContactsAccessDenied != tc.wantDenied || report.ContactsSyncFailed != tc.wantFailed {
				t.Fatalf("report = %v, want denied %t failed %t", report, tc.wantDenied, tc.wantFailed)
			}
			if got := contactIDs(f.cache.Contacts()); got != "old," {
				t.Fatalf("the cached contacts changed to %q", got)
			}
			if f.cache.Count("ReplaceContacts") != 0 {
				t.Fatal("a failed read must not replace the contacts")
			}
			if !f.recovery.MailSyncReady() {
				t.Fatal("a contacts failure left mail writes blocked")
			}
		})
	}
}

func TestSynchronizeAccountReportsAContactsCacheFailureWithoutFailingMail(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t)
	f.cache.SeedContacts(syntheticContact(t, "old", "Old Example", "old@example.test"))
	f.cache.Fail("ReplaceContacts", errors.New("synthetic cache failure"))
	f.provider.Contacts = []domainmail.Contact{syntheticContact(t, "new", "New Example", "new@example.test")}

	report, err := f.workflow.SynchronizeAccount(context.Background(), syncStart, nil)
	if err != nil || !report.ContactsSyncFailed || report.ContactsAccessDenied {
		t.Fatalf("SynchronizeAccount() = %v, %v", report, err)
	}
	if got := contactIDs(f.cache.Contacts()); got != "old," {
		t.Fatalf("the cached contacts changed to %q", got)
	}
	if !f.recovery.MailSyncReady() {
		t.Fatal("a contacts cache failure left mail writes blocked")
	}
}

func TestSynchronizeAccountReturnsWhatEndsTheSyncFromTheContactsRead(t *testing.T) {
	t.Parallel()
	for name, providerErr := range map[string]error{
		"canceled":         context.Canceled,
		"deadline":         context.DeadlineExceeded,
		"sign-in required": appshared.ErrSignInRequired,
		"account mismatch": appshared.ErrAccountMismatch,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newMailFixture(t)
			f.provider.ContactsFn = func() ([]domainmail.Contact, error) { return nil, providerErr }

			_, err := f.workflow.SynchronizeAccount(context.Background(), syncStart, nil)
			if !errors.Is(err, providerErr) {
				t.Fatalf("error = %v, want %v", err, providerErr)
			}
			if f.recovery.MailSyncReady() {
				t.Fatal("an abandoned sync must leave mail writes blocked")
			}
		})
	}
}

func TestSynchronizeAccountReturnsACancelledContextFromTheContactsRead(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	f.provider.ContactsFn = func() ([]domainmail.Contact, error) {
		cancel()
		return nil, errors.New("synthetic failure after cancellation")
	}
	if _, err := f.workflow.SynchronizeAccount(ctx, syncStart, nil); err == nil {
		t.Fatal("a sync whose context ended must report it")
	}
}

func TestSynchronizeAccountHandlesAFailedCapabilityReadForContacts(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t)
	f.provider.CapabilitiesFn = func() (domainaccount.MailCapabilities, error) {
		return domainaccount.MailCapabilities{}, errors.New("synthetic failure")
	}
	report, err := f.workflow.SynchronizeAccount(context.Background(), syncStart, nil)
	if err != nil || !report.ContactsSyncFailed {
		t.Fatalf("SynchronizeAccount() = %v, %v; want a failed contacts sync and a finished mail sync", report, err)
	}
	if f.provider.Count("ListContacts") != 0 {
		t.Fatal("contacts were read without knowing the capability")
	}

	g := newMailFixture(t)
	g.provider.CapabilitiesFn = func() (domainaccount.MailCapabilities, error) {
		return domainaccount.MailCapabilities{}, appshared.ErrSignInRequired
	}
	if _, err := g.workflow.SynchronizeAccount(context.Background(), syncStart, nil); !errors.Is(err, appshared.ErrSignInRequired) {
		t.Fatalf("error = %v, want sign-in required", err)
	}
}
