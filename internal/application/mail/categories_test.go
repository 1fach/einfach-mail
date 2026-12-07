package mail_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"einfach-mail/internal/application/applicationtest"
	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

func names(t *testing.T, raws ...string) []domainmail.CategoryName {
	t.Helper()
	list := make([]domainmail.CategoryName, 0, len(raws))
	for _, raw := range raws {
		list = append(list, applicationtest.Must(domainmail.ParseCategoryName(raw)))
	}
	return list
}

func values(list []domainmail.CategoryName) string {
	raws := make([]string, 0, len(list))
	for _, name := range list {
		raws = append(raws, name.Value())
	}
	return strings.Join(raws, ",")
}

func master(t *testing.T, id, name string, color domainmail.CategoryColor) domainmail.MasterCategory {
	t.Helper()
	return applicationtest.Must(domainmail.NewMasterCategory(id, applicationtest.Must(domainmail.ParseCategoryName(name)), color))
}

// categorized caches a message in folder that carries current categories.
func (f *mailFixture) categorized(
	folder domainmail.FolderReference,
	id string,
	current domainshared.Option[[]domainmail.CategoryName],
) domainshared.MessageID {
	messageID := applicationtest.MessageID(id)
	metadata := domainmail.NewMessageMetadata(
		domainmail.NewMessageOrigin(
			domainshared.Some(mustMailbox("from@example.test", domainshared.None[string]())),
			domainshared.None[domainmail.Mailbox](),
		),
		time.Date(2030, 1, 7, 9, 0, 0, 0, time.UTC),
		domainmail.ReadStateUnread,
	).WithCategories(current)
	f.cache.SeedMessage(domainmail.NewMessage(folder, messageID, metadata), domainshared.None[domainmail.MessageBody]())
	return messageID
}

func (f *mailFixture) categoriesOf(t *testing.T, folder domainmail.FolderReference, id domainshared.MessageID) domainshared.Option[[]domainmail.CategoryName] {
	t.Helper()
	return f.cached(t, folder, id).Metadata().Categories()
}

func TestSetMessageCategoriesCommitsTheMarkerBeforeDispatchThenStoresTheConfirmedList(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	id := f.categorized(f.inbox, "k1", domainshared.Some(names(t, "Old")))
	var markerAtDispatch bool
	var cachedAtDispatch string
	f.provider.OnWrite = func(method string) {
		if method != "SetMessageCategories" {
			return
		}
		markerAtDispatch = f.cache.WriteMarker(f.inbox)
		current, _ := f.categoriesOf(t, f.inbox, id).Get()
		cachedAtDispatch = values(current)
	}

	outcome, err := f.workflow.SetMessageCategories(context.Background(), f.inbox, id, names(t, "Work", "Home"))
	if err != nil || outcome.CacheErr != nil || values(outcome.Categories) != "Work,Home" {
		t.Fatalf("SetMessageCategories() = %+v, %v", outcome, err)
	}
	if !markerAtDispatch {
		t.Fatal("the recovery marker was not committed before the provider request")
	}
	if cachedAtDispatch != "Old" {
		t.Fatalf("the cache held %q at dispatch; it must not change before the server confirms", cachedAtDispatch)
	}
	if got, ok := f.categoriesOf(t, f.inbox, id).Get(); !ok || values(got) != "Work,Home" {
		t.Fatalf("cached categories = %v, %v", values(got), ok)
	}
	if f.cache.WriteMarker(f.inbox) {
		t.Fatal("a confirmed update left the folder marker behind")
	}
	if got := f.countCalls("SetMessageCategories"); got != 1 {
		t.Fatalf("provider requests = %d, want 1", got)
	}
}

func TestSetMessageCategoriesNormalizesBeforeDispatchAndWorksInEveryFolder(t *testing.T) {
	t.Parallel()
	for name, pick := range map[string]func(f *mailFixture) domainmail.FolderReference{
		"inbox":   func(f *mailFixture) domainmail.FolderReference { return f.inbox },
		"archive": func(f *mailFixture) domainmail.FolderReference { return f.archive },
		"deleted": func(f *mailFixture) domainmail.FolderReference { return f.deleted },
		"junk":    func(f *mailFixture) domainmail.FolderReference { return f.junk },
		"custom":  func(f *mailFixture) domainmail.FolderReference { return f.custom },
		"child":   func(f *mailFixture) domainmail.FolderReference { return f.child },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newMailFixture(t).synced(t)
			folder := pick(f)
			id := f.categorized(folder, "k1", domainshared.None[[]domainmail.CategoryName]())

			outcome, err := f.workflow.SetMessageCategories(context.Background(), folder, id, names(t, "Work", "work", "Home", "WORK"))
			if err != nil || values(outcome.Categories) != "Work,Home" {
				t.Fatalf("SetMessageCategories() = %+v, %v", outcome, err)
			}
			writes := f.provider.CategoryWrites()
			if len(writes) != 1 || values(writes[0]) != "Work,Home" {
				t.Fatalf("the provider received %d writes, first %q; want the deduplicated list once", len(writes), values(first(writes)))
			}
		})
	}
}

func first(lists [][]domainmail.CategoryName) []domainmail.CategoryName {
	if len(lists) == 0 {
		return nil
	}
	return lists[0]
}

func TestSetMessageCategoriesClearsAllWithAnEmptyList(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	id := f.categorized(f.inbox, "k1", domainshared.Some(names(t, "Old")))

	outcome, err := f.workflow.SetMessageCategories(context.Background(), f.inbox, id, nil)
	if err != nil || outcome.Categories == nil || len(outcome.Categories) != 0 {
		t.Fatalf("SetMessageCategories(nil) = %+v, %v", outcome, err)
	}
	writes := f.provider.CategoryWrites()
	if len(writes) != 1 || len(writes[0]) != 0 {
		t.Fatalf("writes = %v, want one empty list", writes)
	}
	if got, ok := f.categoriesOf(t, f.inbox, id).Get(); !ok || len(got) != 0 {
		t.Fatalf("cached categories = %v, %v; want known none", got, ok)
	}
}

func TestSetMessageCategoriesAcceptsAServerReorderingAndRecasing(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	id := f.categorized(f.inbox, "k1", domainshared.Some(names(t)))
	f.provider.SetCategoriesFn = func([]domainmail.CategoryName) ([]domainmail.CategoryName, error) {
		return names(t, "HOME", "work"), nil
	}

	outcome, err := f.workflow.SetMessageCategories(context.Background(), f.inbox, id, names(t, "Work", "Home"))
	if err != nil || outcome.CacheErr != nil {
		t.Fatalf("SetMessageCategories() = %+v, %v", outcome, err)
	}
	if got, _ := f.categoriesOf(t, f.inbox, id).Get(); values(got) != "HOME,work" {
		t.Fatalf("the cache must hold what the server confirmed, got %q", values(got))
	}
}

func TestSetMessageCategoriesRefusesBeforeAnyMarkerOrRequest(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	var many []string
	for i := 0; i <= domainmail.MaxMessageCategories; i++ {
		many = append(many, fmt.Sprintf("c%d", i))
	}
	for name, tc := range map[string]struct {
		want error
		do   func(f *mailFixture) error
	}{
		"capability missing": {appshared.ErrUnsupportedOperation, func(f *mailFixture) error {
			f.provider.Capabilities = domainaccount.NewMailCapabilities(domainaccount.MailActionSetReadState)
			_, err := f.workflow.SetMessageCategories(ctx, f.inbox, f.categorized(f.inbox, "k1", domainshared.None[[]domainmail.CategoryName]()), names(t, "Work"))
			return err
		}},
		"too many categories": {domainmail.ErrTooManyCategories, func(f *mailFixture) error {
			_, err := f.workflow.SetMessageCategories(ctx, f.inbox, f.categorized(f.inbox, "k1", domainshared.None[[]domainmail.CategoryName]()), names(t, many...))
			return err
		}},
		"zero name": {domainmail.ErrInvalidCategoryName, func(f *mailFixture) error {
			_, err := f.workflow.SetMessageCategories(ctx, f.inbox, f.categorized(f.inbox, "k1", domainshared.None[[]domainmail.CategoryName]()), []domainmail.CategoryName{{}})
			return err
		}},
		"message not cached (server search hit)": {appmail.ErrMessageNotCached, func(f *mailFixture) error {
			_, err := f.workflow.SetMessageCategories(ctx, f.inbox, applicationtest.MessageID("search-hit"), names(t, "Work"))
			return err
		}},
		"another account": {appshared.ErrAccountMismatch, func(f *mailFixture) error {
			foreign := applicationtest.FolderRef(applicationtest.AccountID("other"), "inbox")
			_, err := f.workflow.SetMessageCategories(ctx, foreign, applicationtest.MessageID("x"), names(t, "Work"))
			return err
		}},
		"folder already blocked by a marker": {appmail.ErrFolderSyncRequired, func(f *mailFixture) error {
			id := f.categorized(f.inbox, "k1", domainshared.None[[]domainmail.CategoryName]())
			if err := f.cache.RequireFolderWriteSync(ctx, f.inbox); err != nil {
				t.Fatal(err)
			}
			_, err := f.workflow.SetMessageCategories(ctx, f.inbox, id, names(t, "Work"))
			return err
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newMailFixture(t).synced(t)
			err := tc.do(f)
			if !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
			if got := f.writes(); got != 0 {
				t.Fatalf("a refused update reached the provider %d times", got)
			}
			if name != "folder already blocked by a marker" && f.cache.WriteMarker(f.inbox) {
				t.Fatal("a refused update committed a recovery marker")
			}
		})
	}
}

func TestSetMessageCategoriesRefusesBeforeTheAccountHasSynced(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t)
	_, err := f.workflow.SetMessageCategories(context.Background(), f.inbox, f.message, names(t, "Work"))
	if !errors.Is(err, appmail.ErrAccountSyncRequired) {
		t.Fatalf("error = %v, want ErrAccountSyncRequired", err)
	}
	if f.writes() != 0 {
		t.Fatal("an unsynced account reached the provider")
	}
}

func TestSetMessageCategoriesDefiniteFailureClearsTheMarkerAndKeepsTheValue(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	id := f.categorized(f.inbox, "k1", domainshared.Some(names(t, "Old")))
	f.provider.SetCategoriesFn = func([]domainmail.CategoryName) ([]domainmail.CategoryName, error) {
		return nil, appshared.ErrAccessDenied
	}

	_, err := f.workflow.SetMessageCategories(context.Background(), f.inbox, id, names(t, "Work"))
	if !errors.Is(err, appshared.ErrAccessDenied) {
		t.Fatalf("error = %v, want access denied", err)
	}
	if f.cache.WriteMarker(f.inbox) {
		t.Fatal("a definite failure left the folder blocked")
	}
	if got, _ := f.categoriesOf(t, f.inbox, id).Get(); values(got) != "Old" {
		t.Fatalf("a failed update changed the cache to %q", values(got))
	}
}

func TestSetMessageCategoriesUncertainOutcomesKeepTheMarkerAndSendOnce(t *testing.T) {
	t.Parallel()
	for name, providerErr := range map[string]error{
		"unknown":  appmail.ErrMessageUpdateOutcomeUnknown,
		"canceled": context.Canceled,
		"deadline": context.DeadlineExceeded,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newMailFixture(t).synced(t)
			id := f.categorized(f.inbox, "k1", domainshared.Some(names(t, "Old")))
			f.provider.SetCategoriesFn = func([]domainmail.CategoryName) ([]domainmail.CategoryName, error) {
				return nil, providerErr
			}

			_, err := f.workflow.SetMessageCategories(context.Background(), f.inbox, id, names(t, "Work"))
			if !errors.Is(err, providerErr) {
				t.Fatalf("error = %v, want %v", err, providerErr)
			}
			if !f.cache.WriteMarker(f.inbox) {
				t.Fatal("an uncertain outcome cleared the recovery marker")
			}
			if got := f.countCalls("SetMessageCategories"); got != 1 {
				t.Fatalf("provider requests = %d, want exactly 1 (no automatic retry)", got)
			}
			if got, _ := f.categoriesOf(t, f.inbox, id).Get(); values(got) != "Old" {
				t.Fatalf("an uncertain update changed the cache to %q", values(got))
			}
		})
	}
}

func TestSetMessageCategoriesRejectsAConfirmationOfAnotherSet(t *testing.T) {
	t.Parallel()
	for name, confirmed := range map[string][]string{
		"subset":   {"Work"},
		"superset": {"Work", "Home", "Extra"},
		"other":    {"Work", "Elsewhere"},
		"none":     {},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newMailFixture(t).synced(t)
			id := f.categorized(f.inbox, "k1", domainshared.Some(names(t, "Old")))
			f.provider.SetCategoriesFn = func([]domainmail.CategoryName) ([]domainmail.CategoryName, error) {
				return names(t, confirmed...), nil
			}

			_, err := f.workflow.SetMessageCategories(context.Background(), f.inbox, id, names(t, "Work", "Home"))
			if !errors.Is(err, appmail.ErrMessageUpdateOutcomeUnknown) {
				t.Fatalf("error = %v, want outcome unknown", err)
			}
			if !f.cache.WriteMarker(f.inbox) {
				t.Fatal("a mismatched confirmation cleared the recovery marker")
			}
			if got, _ := f.categoriesOf(t, f.inbox, id).Get(); values(got) != "Old" {
				t.Fatalf("a mismatched confirmation changed the cache to %q", values(got))
			}
		})
	}
}

func TestSetMessageCategoriesCacheFailureAfterConfirmationKeepsTheFolderBlocked(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	id := f.categorized(f.inbox, "k1", domainshared.Some(names(t, "Old")))
	cacheErr := errors.New("synthetic cache failure")
	f.cache.Fail("SetMessageCategories", cacheErr)

	outcome, err := f.workflow.SetMessageCategories(context.Background(), f.inbox, id, names(t, "Work"))
	if err != nil {
		t.Fatalf("a confirmed write must not fail: %v", err)
	}
	if !errors.Is(outcome.CacheErr, cacheErr) || values(outcome.Categories) != "Work" {
		t.Fatalf("outcome = %+v, want the confirmed list with the cache error", outcome)
	}
	if !f.cache.WriteMarker(f.inbox) {
		t.Fatal("the marker was cleared although the cache never stored the list")
	}
}

func TestSetMessageCategoriesFailureMessagesNeverNameACategory(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	id := f.categorized(f.inbox, "k1", domainshared.None[[]domainmail.CategoryName]())
	f.provider.SetCategoriesFn = func([]domainmail.CategoryName) ([]domainmail.CategoryName, error) {
		return names(t, "Elsewhere"), nil
	}
	_, err := f.workflow.SetMessageCategories(context.Background(), f.inbox, id, names(t, "Confidential Project"))
	if err == nil || strings.Contains(err.Error(), "Confidential") || strings.Contains(err.Error(), "Elsewhere") {
		t.Fatalf("error = %v must not carry a category name", err)
	}
}

func TestListMasterCategoriesReadsTheCacheOnly(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t)
	f.cache.SeedMasterCategories(master(t, "id-1", "Work", domainmail.CategoryColorPreset7), master(t, "id-2", "Home", domainmail.CategoryColorNone))

	got, err := f.workflow.ListMasterCategories(context.Background())
	if err != nil || len(got) != 2 || got[0].DisplayName().Value() != "Work" || got[1].DisplayName().Value() != "Home" {
		t.Fatalf("ListMasterCategories() = %v, %v", got, err)
	}
	if f.provider.Count("ListMasterCategories") != 0 {
		t.Fatal("reading the catalog must not call the provider")
	}
	f.cache.Fail("ListMasterCategories", appshared.ErrCacheUnavailable)
	if _, err := f.workflow.ListMasterCategories(context.Background()); !errors.Is(err, appshared.ErrCacheUnavailable) {
		t.Fatalf("error = %v, want the cache failure", err)
	}
}

func TestSynchronizeAccountCachesTheMasterCategoriesInProviderOrder(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t)
	f.provider.MasterCategories = []domainmail.MasterCategory{
		master(t, "id-2", "Zeta", domainmail.CategoryColorPreset1),
		master(t, "id-1", "Alpha", domainmail.CategoryColorNone),
	}

	report, err := f.workflow.SynchronizeAccount(context.Background(), syncStart, nil)
	if err != nil || report.MasterCategoriesAccessDenied || report.MasterCategoriesSyncFailed {
		t.Fatalf("SynchronizeAccount() = %v, %v", report, err)
	}
	got := f.cache.MasterCategories()
	if len(got) != 2 || got[0].ID() != "id-2" || got[1].ID() != "id-1" {
		t.Fatalf("cached catalog = %v", got)
	}
}

func TestSynchronizeAccountReplacesAStaleCatalogWithAnEmptyOne(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t)
	f.cache.SeedMasterCategories(master(t, "old", "Old", domainmail.CategoryColorNone))
	if _, err := f.workflow.SynchronizeAccount(context.Background(), syncStart, nil); err != nil {
		t.Fatal(err)
	}
	if got := f.cache.MasterCategories(); len(got) != 0 {
		t.Fatalf("a successful empty read must clear the catalog, got %v", got)
	}
}

func TestSynchronizeAccountSkipsTheCatalogWithoutTheCapability(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t)
	f.provider.Capabilities = domainaccount.NewMailCapabilities(domainaccount.MailActionSetReadState)
	f.cache.SeedMasterCategories(master(t, "old", "Old", domainmail.CategoryColorNone))

	report, err := f.workflow.SynchronizeAccount(context.Background(), syncStart, nil)
	if err != nil || report.MasterCategoriesAccessDenied || report.MasterCategoriesSyncFailed {
		t.Fatalf("SynchronizeAccount() = %v, %v", report, err)
	}
	if f.provider.Count("ListMasterCategories") != 0 || f.cache.Count("ReplaceMasterCategories") != 0 {
		t.Fatal("an account without the capability must not touch the catalog")
	}
}

func TestSynchronizeAccountKeepsTheCatalogWhenItCannotBeRead(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		err        error
		wantDenied bool
		wantFailed bool
	}{
		"access denied":       {appshared.ErrAccessDenied, true, false},
		"unsupported":         {appshared.ErrUnsupportedOperation, false, false},
		"service unavailable": {appshared.ErrServiceUnavailable, false, true},
		"other":               {errors.New("synthetic failure"), false, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newMailFixture(t)
			f.cache.SeedMasterCategories(master(t, "old", "Old", domainmail.CategoryColorNone))
			f.provider.MasterCategoriesFn = func() ([]domainmail.MasterCategory, error) { return nil, tc.err }

			report, err := f.workflow.SynchronizeAccount(context.Background(), syncStart, nil)
			if err != nil {
				t.Fatalf("a catalog failure must not fail the mail sync: %v", err)
			}
			if report.MasterCategoriesAccessDenied != tc.wantDenied || report.MasterCategoriesSyncFailed != tc.wantFailed {
				t.Fatalf("report = %v, want denied %t failed %t", report, tc.wantDenied, tc.wantFailed)
			}
			if got := f.cache.MasterCategories(); len(got) != 1 || got[0].ID() != "old" {
				t.Fatalf("the cached catalog changed to %v", got)
			}
			if f.cache.Count("ReplaceMasterCategories") != 0 {
				t.Fatal("a failed read must not replace the catalog")
			}
			if !f.recovery.MailSyncReady() {
				t.Fatal("a catalog failure left mail writes blocked")
			}
		})
	}
}

func TestSynchronizeAccountReportsACatalogCacheFailureWithoutFailingMail(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t)
	f.cache.Fail("ReplaceMasterCategories", errors.New("synthetic cache failure"))

	report, err := f.workflow.SynchronizeAccount(context.Background(), syncStart, nil)
	if err != nil || !report.MasterCategoriesSyncFailed || report.MasterCategoriesAccessDenied {
		t.Fatalf("SynchronizeAccount() = %v, %v", report, err)
	}
	if !f.recovery.MailSyncReady() {
		t.Fatal("a catalog cache failure left mail writes blocked")
	}
}

func TestSynchronizeAccountReturnsCancellationFromTheCatalogRead(t *testing.T) {
	t.Parallel()
	for name, providerErr := range map[string]error{"canceled": context.Canceled, "deadline": context.DeadlineExceeded} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newMailFixture(t)
			f.provider.MasterCategoriesFn = func() ([]domainmail.MasterCategory, error) { return nil, providerErr }

			_, err := f.workflow.SynchronizeAccount(context.Background(), syncStart, nil)
			if !errors.Is(err, providerErr) {
				t.Fatalf("error = %v, want %v", err, providerErr)
			}
			if f.recovery.MailSyncReady() {
				t.Fatal("a cancelled sync must leave mail writes blocked")
			}
		})
	}
}
