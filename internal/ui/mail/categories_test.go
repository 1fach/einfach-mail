package mail

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	appaccount "einfach-mail/internal/application/account"
	"einfach-mail/internal/application/applicationtest"
	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

const (
	categorizedRow   = "Alice <alice@example.test>. Budget review"
	plainRow         = "Bob <bob@example.test>. Plain note"
	legacyRow        = "Carol <carol@example.test>. Weekly digest"
	categoriesDenied = "Category names and colors could not be read because mailbox settings access was not granted."
	categoriesFailed = "Category names and colors could not be refreshed."
)

func reviewCaps() domainaccount.Capabilities { return fullCaps().WithWritePermissionReview() }

func categoryList(t *testing.T, names ...string) []domainmail.CategoryName {
	t.Helper()
	out := make([]domainmail.CategoryName, 0, len(names))
	for _, raw := range names {
		out = append(out, applicationtest.Must(domainmail.ParseCategoryName(raw)))
	}
	return out
}

func masterCategory(t *testing.T, id, name string, color domainmail.CategoryColor) domainmail.MasterCategory {
	t.Helper()
	return applicationtest.Must(domainmail.NewMasterCategory(id, applicationtest.Must(domainmail.ParseCategoryName(name)), color))
}

func categorized(t *testing.T, m domainmail.Message, names ...string) domainmail.Message {
	t.Helper()
	return domainmail.NewMessage(m.Folder(), m.ID(), m.Metadata().WithCategories(domainshared.Some(categoryList(t, names...))))
}

type categoriesHarness struct {
	*mailTestHarness
	tt *ui.Tester
}

// newCategoriesHarness caches an Inbox with a message in three cataloged
// categories, a message with none and a message in one category the catalog
// lacks, and waits for the first sync.
func newCategoriesHarness(t *testing.T, caps domainaccount.Capabilities, configure func(*mailTestHarness)) *categoriesHarness {
	t.Helper()
	h := newMailTestHarness(t, caps)
	catalog := []domainmail.MasterCategory{
		masterCategory(t, "c-urgent", "Urgent", domainmail.CategoryColorPreset0),
		masterCategory(t, "c-work", "Work", domainmail.CategoryColorPreset7),
		masterCategory(t, "c-finance", "Finance", domainmail.CategoryColorPreset4),
	}
	h.provider.MasterCategories = catalog
	h.cache.SeedMasterCategories(catalog...)
	if configure != nil {
		configure(h)
	}
	none := domainshared.None[domainmail.FollowUpFlagStatus]()
	body := func(id string) domainshared.Option[domainmail.MessageBody] {
		return domainshared.Some(domainmail.NewMessageBody(domainmail.BodyTypeText, "Body for "+id))
	}
	a := categorized(t, makeTestMessage(h.inboxRef, "a1", "Alice", "alice@example.test", "Budget review", "Preview a", h.now.Add(-time.Hour), domainmail.ReadStateRead, none), "Urgent", "Work", "Finance")
	b := makeTestMessage(h.inboxRef, "b1", "Bob", "bob@example.test", "Plain note", "Preview b", h.now.Add(-2*time.Hour), domainmail.ReadStateRead, none)
	c := categorized(t, makeTestMessage(h.inboxRef, "c1", "Carol", "carol@example.test", "Weekly digest", "Preview c", h.now.Add(-3*time.Hour), domainmail.ReadStateRead, none), "Legacy")
	for _, m := range []domainmail.Message{a, b, c} {
		h.cache.SeedMessage(m, body(m.ID().Value()))
	}
	tt := ui.NewTester(h.renderShell, 1600, 900)
	t.Cleanup(h.view.Close)
	h.waitSynced(t, tt)
	return &categoriesHarness{mailTestHarness: h, tt: tt}
}

func (h *categoriesHarness) open(t *testing.T, row, bodyID string) {
	t.Helper()
	if err := h.tt.Click(row); err != nil {
		t.Fatalf("select %q: %v", row, err)
	}
	waitMailUntil(t, h.tt, func() bool { return h.tt.HasText("Body for " + bodyID) }, "message opened")
}

func (h *categoriesHarness) checkbox(name string) (ui.AccessInfo, bool) {
	return h.tt.AccessByRole(ui.RoleCheckBox, name)
}

func (h *categoriesHarness) toggle(t *testing.T, name string) {
	t.Helper()
	info, ok := h.checkbox(name)
	if !ok {
		t.Fatalf("category %q is not offered; texts=%q", name, h.tt.Texts())
	}
	h.tt.ClickAt(info.Bounds.X+info.Bounds.W/2, info.Bounds.Y+info.Bounds.H/2)
	h.tt.Frame()
}

func (h *categoriesHarness) press(t *testing.T, label string) {
	t.Helper()
	info, ok := h.tt.AccessByRole(ui.RoleButton, label)
	if !ok {
		t.Fatalf("button %q not shown; texts=%q", label, h.tt.Texts())
	}
	h.tt.ClickAt(info.Bounds.X+info.Bounds.W/2, info.Bounds.Y+info.Bounds.H/2)
	h.tt.Frame()
}

func (h *categoriesHarness) openPicker(t *testing.T, row, bodyID string) {
	t.Helper()
	h.open(t, row, bodyID)
	clickCommandBarAction(t, h.tt, "Categories")
	waitMailUntil(t, h.tt, func() bool { return h.tt.HasText("Apply") }, "category picker")
}

func TestListShowsTwoCategoryChipsAndACountOfTheRest(t *testing.T) {
	h := newCategoriesHarness(t, fullCaps(), nil)
	for _, name := range []string{"Urgent", "Work"} {
		if !h.tt.HasText(name) {
			t.Errorf("row chip %q missing; texts=%q", name, h.tt.Texts())
		}
	}
	if h.tt.HasText("Finance") {
		t.Error("the third category must fold into the +N badge, not show as a chip")
	}
	if !h.tt.HasText("+1") {
		t.Errorf("the +1 badge is missing; texts=%q", h.tt.Texts())
	}
	if !h.tt.HasText("Legacy") {
		t.Error("an uncataloged category still shows as a chip")
	}
	info, ok := h.tt.Access(categorizedRow)
	if !ok || !strings.Contains(info.Description, "Categories: Urgent, Work, Finance") {
		t.Fatalf("row description = %q, want every category name", info.Description)
	}
	plain, _ := h.tt.Access(plainRow)
	if strings.Contains(plain.Description, "Categories") {
		t.Errorf("an uncategorized row describes categories: %q", plain.Description)
	}
}

func TestReaderShowsEveryCategoryChip(t *testing.T) {
	h := newCategoriesHarness(t, fullCaps(), nil)
	h.open(t, categorizedRow, "message-a1")
	if !h.tt.HasText("Finance") {
		t.Fatalf("the reader must show all categories; texts=%q", h.tt.Texts())
	}
}

func TestCategoriesCommandNeedsTheCapabilityAndACachedMessage(t *testing.T) {
	h := newCategoriesHarness(t, fullCaps(), nil)
	h.open(t, categorizedRow, "message-a1")
	if info, ok := readerButton(h.tt, "Categories"); !ok || info.Disabled {
		t.Fatalf("Categories = %+v, ok=%v, want an enabled command", info, ok)
	}

	noCaps := newCategoriesHarness(t, domainaccount.NewCapabilities(
		domainaccount.NewMailCapabilities(domainaccount.MailActionSetReadState), domainaccount.ViewOnlyCalendarCapabilities()), nil)
	noCaps.open(t, categorizedRow, "message-a1")
	if _, ok := readerButton(noCaps.tt, "Categories"); ok {
		t.Error("an account without SetCategories shows the Categories command")
	}
}

func TestCategoriesCommandIsDisabledWhileTheFolderNeedsASync(t *testing.T) {
	h := newCategoriesHarness(t, fullCaps(), nil)
	h.open(t, categorizedRow, "message-a1")
	h.view.folderWriteSyncReq = true
	h.tt.Frame()
	requireCommandDisabled(t, h.tt, "Categories")
}

func TestPickerListsTheCatalogAndAssignedCategoriesWithCurrentChoicesChecked(t *testing.T) {
	h := newCategoriesHarness(t, fullCaps(), nil)
	h.openPicker(t, legacyRow, "message-c1")
	for name, want := range map[string]bool{"Urgent": false, "Work": false, "Finance": false, "Legacy": true} {
		info, ok := h.checkbox(name)
		if !ok {
			t.Fatalf("picker omits %q; texts=%q", name, h.tt.Texts())
		}
		if info.Checked != want {
			t.Errorf("%q checked = %v, want %v", name, info.Checked, want)
		}
	}
	if info, _ := h.tt.AccessByRole(ui.RoleButton, "Apply"); !info.Disabled {
		t.Error("Apply is enabled before anything changed")
	}
}

func TestApplyWritesTheChosenCategoriesOnce(t *testing.T) {
	h := newCategoriesHarness(t, fullCaps(), nil)
	h.openPicker(t, categorizedRow, "message-a1")
	h.toggle(t, "Work")
	h.press(t, "Apply")
	waitMailUntil(t, h.tt, func() bool { return h.tt.HasText("Categories updated.") }, "categories confirmed")

	writes := h.provider.CategoryWrites()
	if len(writes) != 1 || len(writes[0]) != 2 || writes[0][0].Value() != "Urgent" || writes[0][1].Value() != "Finance" {
		t.Fatalf("writes = %v, want one write of Urgent and Finance", writes)
	}
	if h.tt.HasText("Work") {
		t.Error("the removed category still shows")
	}
	if h.view.messageUpdateActive || h.view.categoryPicker.open {
		t.Error("the write left the picker open or the view busy")
	}
}

func TestCancelSendsNothing(t *testing.T) {
	h := newCategoriesHarness(t, fullCaps(), nil)
	h.openPicker(t, categorizedRow, "message-a1")
	h.toggle(t, "Work")
	h.press(t, "Cancel")
	if len(h.provider.CategoryWrites()) != 0 {
		t.Fatal("Cancel sent a write")
	}
	if !h.tt.HasText("Work") {
		t.Error("Cancel changed the message")
	}
}

func TestClearAllSendsAnEmptyList(t *testing.T) {
	h := newCategoriesHarness(t, fullCaps(), nil)
	h.openPicker(t, categorizedRow, "message-a1")
	h.press(t, "Clear all")
	for _, name := range []string{"Urgent", "Work", "Finance"} {
		if info, _ := h.checkbox(name); info.Checked {
			t.Errorf("%q is still checked after Clear all", name)
		}
	}
	h.press(t, "Apply")
	waitMailUntil(t, h.tt, func() bool { return h.tt.HasText("Categories updated.") }, "categories cleared")
	writes := h.provider.CategoryWrites()
	if len(writes) != 1 || writes[0] == nil || len(writes[0]) != 0 {
		t.Fatalf("writes = %#v, want one empty, non-nil list", writes)
	}
}

func TestRemovingAnUncatalogedCategoryWrites(t *testing.T) {
	h := newCategoriesHarness(t, fullCaps(), nil)
	h.openPicker(t, legacyRow, "message-c1")
	h.toggle(t, "Legacy")
	h.press(t, "Apply")
	waitMailUntil(t, h.tt, func() bool { return h.tt.HasText("Categories updated.") }, "categories confirmed")
	if writes := h.provider.CategoryWrites(); len(writes) != 1 || len(writes[0]) != 0 {
		t.Fatalf("writes = %v, want one empty list", writes)
	}
}

func TestADeniedCategoryWriteSaysSoAndOffersAPermissionReview(t *testing.T) {
	h := newCategoriesHarness(t, reviewCaps(), func(h *mailTestHarness) {
		h.provider.SetCategoriesFn = func([]domainmail.CategoryName) ([]domainmail.CategoryName, error) {
			return nil, appshared.ErrAccessDenied
		}
	})
	h.openPicker(t, categorizedRow, "message-a1")
	h.toggle(t, "Work")
	h.press(t, "Apply")
	waitMailUntil(t, h.tt, func() bool { return h.tt.HasText("The mail server denied the change.") }, "denial notice")
	if info, ok := h.tt.AccessByRole(ui.RoleButton, "Review mail permissions…"); !ok || info.Disabled {
		t.Error("a denied write offers no permission review")
	}
	if !h.tt.HasText("Work") {
		t.Error("a failed write removed the category from the message")
	}
	if len(h.provider.CategoryWrites()) != 1 {
		t.Errorf("writes = %d, want 1: a denied write is never retried", len(h.provider.CategoryWrites()))
	}
}

func TestAnUncertainCategoryWriteBlocksFurtherWritesUntilSync(t *testing.T) {
	h := newCategoriesHarness(t, fullCaps(), func(h *mailTestHarness) {
		h.provider.SetCategoriesFn = func([]domainmail.CategoryName) ([]domainmail.CategoryName, error) {
			return nil, appmail.ErrMessageUpdateOutcomeUnknown
		}
	})
	h.openPicker(t, categorizedRow, "message-a1")
	h.toggle(t, "Work")
	h.press(t, "Apply")
	waitMailUntil(t, h.tt, func() bool { return h.tt.HasText("may have changed the categories") }, "unknown-outcome notice")
	requireCommandDisabled(t, h.tt, "Categories")
	if len(h.provider.CategoryWrites()) != 1 {
		t.Errorf("writes = %d, want 1", len(h.provider.CategoryWrites()))
	}
}

func TestADeniedCatalogReadShowsANonBlockingNote(t *testing.T) {
	h := newCategoriesHarness(t, reviewCaps(), func(h *mailTestHarness) {
		h.provider.MasterCategoriesFn = func() ([]domainmail.MasterCategory, error) { return nil, appshared.ErrAccessDenied }
	})
	if !h.tt.HasText(categoriesDenied) {
		t.Fatalf("the denied catalog note is missing; texts=%q", h.tt.Texts())
	}
	if !h.tt.HasText("Budget review") {
		t.Error("a denied catalog blocked the message list")
	}
	if info, ok := h.tt.AccessByRole(ui.RoleButton, "Review permissions…"); !ok || info.Disabled {
		t.Error("the note offers no permission review")
	}
	h.press(t, "Review permissions…")
	reqs := h.permissionRequests()
	if len(reqs) != 1 || reqs[0] != appaccount.PermissionCurrent {
		t.Fatalf("permission requests = %v, want one PermissionCurrent", reqs)
	}
}

func TestAFailedCatalogReadShowsANonBlockingNote(t *testing.T) {
	h := newCategoriesHarness(t, fullCaps(), func(h *mailTestHarness) {
		h.provider.MasterCategoriesFn = func() ([]domainmail.MasterCategory, error) { return nil, appshared.ErrServiceUnavailable }
	})
	if !h.tt.HasText(categoriesFailed) {
		t.Fatalf("the failed catalog note is missing; texts=%q", h.tt.Texts())
	}
	if h.tt.HasText(categoriesDenied) {
		t.Error("a failed read claims the permission was denied")
	}
	if !h.tt.HasText("Urgent") {
		t.Error("the cached catalog stopped coloring chips")
	}
}

func TestNoteIsAbsentWhenTheCatalogReadSucceeds(t *testing.T) {
	h := newCategoriesHarness(t, fullCaps(), nil)
	if h.tt.HasText(categoriesDenied) || h.tt.HasText(categoriesFailed) {
		t.Error("a healthy catalog shows a note")
	}
}

func TestASyncClosesAPickerOpenedOnTheOldList(t *testing.T) {
	h := newCategoriesHarness(t, fullCaps(), nil)
	h.openPicker(t, categorizedRow, "message-a1")
	h.view.Refresh()
	waitMailUntil(t, h.tt, func() bool {
		return h.view.syncStatus == syncUpToDate && !h.view.syncTaskActive && !h.view.categoryPicker.open
	}, "the sync to close the picker")
	if len(h.provider.CategoryWrites()) != 0 {
		t.Fatal("closing the picker sent a write")
	}
}

func TestCategoriesCommandIsDisabledForAMessageWhoseCategoriesAreUnknown(t *testing.T) {
	h := newCategoriesHarness(t, fullCaps(), nil)
	h.open(t, plainRow, "message-b1")
	requireCommandDisabled(t, h.tt, "Categories")
	if len(h.provider.CategoryWrites()) != 0 {
		t.Fatal("an unknown category list was written")
	}
}
