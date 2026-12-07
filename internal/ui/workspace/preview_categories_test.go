package workspace

import (
	"context"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/application/applicationtest"
	domainmail "einfach-mail/internal/domain/mail"
	uimail "einfach-mail/internal/ui/mail"
)

func TestPreviewSeedsACategoryCatalogAndTwoCategorizedInboxMessages(t *testing.T) {
	account := applicationtest.AccountID("preview-categories")
	folders, messages, bodies := previewSeedMail(account, time.Now())
	cache := newPreviewSessionCache(account, time.Now(), folders, messages, bodies)

	catalog, err := cache.ListMasterCategories(context.Background(), account)
	if err != nil {
		t.Fatalf("ListMasterCategories: %v", err)
	}
	want := []struct {
		name  string
		color domainmail.CategoryColor
	}{
		{"Urgent", domainmail.CategoryColorPreset0},
		{"Work", domainmail.CategoryColorPreset7},
		{"Finance", domainmail.CategoryColorPreset4},
		{"Follow up", domainmail.CategoryColorPreset8},
	}
	if len(catalog) != len(want) {
		t.Fatalf("catalog has %d categories, want %d", len(catalog), len(want))
	}
	for i, w := range want {
		if catalog[i].DisplayName().Value() != w.name || catalog[i].Color() != w.color {
			t.Errorf("catalog[%d] = (%s, %v), want (%s, %v)", i, catalog[i].DisplayName().Value(), catalog[i].Color(), w.name, w.color)
		}
	}

	categorized := 0
	for folder, list := range messages {
		for _, msg := range list {
			if names, ok := msg.Metadata().Categories().Get(); ok && len(names) > 0 {
				categorized++
				if folder.FolderID().Value() != "folder-inbox" {
					t.Errorf("categorized message in %s, want the Inbox", folder.FolderID().Value())
				}
			}
		}
	}
	if categorized != 2 {
		t.Fatalf("%d categorized messages, want 2", categorized)
	}
}

func TestPreviewMailShowsCategoryChips(t *testing.T) {
	w := NewPreviewWorkspace(PreviewOptions{
		Scenario:           PreviewFullAccess,
		InitialDestination: DestinationMail,
		MailViewFactory: func(args FeatureViewArgs) FeaturePane {
			return uimail.NewView(uimail.Options{
				Account:           args.Account,
				Workflow:          args.Session.Mail(),
				RequestPermission: args.RequestPermission,
				PostUI:            args.PostUI,
			})
		},
	})
	tt := ui.NewTester(w.Build, 1600, 900)
	waitWorkspaceUntil(t, tt, func() bool { return tt.HasText("Urgent") && tt.HasText("Finance") }, "category chips")
}
