package mail

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	appmail "einfach-mail/internal/application/mail"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

const syncFailureWant = "Couldn't complete this mail request. Check your connection and try again. " +
	"Cached mail from less than a minute ago."

// alertNames returns the accessible names of the visible alerts.
func alertNames(tt *ui.Tester) []string {
	var names []string
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleAlert && !info.Offscreen {
			names = append(names, info.Name)
		}
	}
	return names
}

// failSync puts the view in the state a failed sync leaves it in, with a
// completed checkpoint so the cached-mail age is known.
func failSync(t *testing.T, h *mailTestHarness, tt *ui.Tester) {
	t.Helper()
	state, err := appmail.RestoreSyncState(appmail.SyncCheckpoint{
		Cutoff:             h.now.Add(-90 * 24 * time.Hour),
		DeltaLink:          domainshared.Some(domainmail.NewDeltaLink("https://example.test/delta")),
		LastSynchronizedAt: domainshared.Some(h.now),
		CheckpointRevision: 1,
	})
	if err != nil {
		t.Fatalf("RestoreSyncState: %v", err)
	}
	h.view.syncState = &state
	h.view.syncStatus = syncFailed
	h.view.syncErr = errors.New("provider unreachable")
	tt.Frame()
}

func TestSyncFailureShowsWarningInfoBarWithSyncAction(t *testing.T) {
	for _, width := range []int{1280, 640} {
		t.Run(fmt.Sprintf("%dx800", width), func(t *testing.T) {
			h := newMailTestHarness(t, allMailCapabilities())
			tt := ui.NewTester(h.renderShell, width, 800)
			defer h.view.Close()
			h.waitSynced(t, tt)
			failSync(t, h, tt)

			var bar *ui.AccessInfo
			for _, info := range tt.AccessAll() {
				if info.Role == ui.RoleAlert && strings.Contains(info.Name, syncFailureWant) {
					candidate := info
					bar = &candidate
				}
			}
			if bar == nil {
				t.Fatalf("no Alert carries the full failure message; alerts=%q texts=%q", alertNames(tt), tt.Texts())
			}
			if !tt.HasText(syncFailureWant) && !hasTextContaining(tt, syncFailureWant) {
				t.Fatalf("failure message is not shown as text; texts=%q", tt.Texts())
			}
			if got := len(alertNames(tt)); got != 1 {
				t.Fatalf("want exactly one alert for a sync failure, got %d: %q", got, alertNames(tt))
			}
			if !tt.HasText("Sync failed") {
				t.Fatalf("header should read the short state %q; texts=%q", "Sync failed", tt.Texts())
			}
			for _, text := range tt.Texts() {
				if strings.Contains(text, "Couldn't complete") && text != bar.Name && !strings.Contains(bar.Name, text) {
					t.Fatalf("failure text leaks outside the InfoBar: %q", text)
				}
			}

			if _, ok := tt.AccessByRole(ui.RoleButton, "Sync mail"); !ok {
				t.Fatalf("InfoBar needs a Sync mail action; texts=%q", tt.Texts())
			}
			if err := tt.Click("Sync mail"); err != nil {
				t.Fatalf("click Sync mail: %v", err)
			}
			waitMailUntil(t, tt, func() bool {
				return h.view.syncStatus == syncUpToDate && !h.view.syncTaskActive
			}, "Sync mail action to run a sync")
			if got := alertNames(tt); len(got) != 0 {
				t.Fatalf("failure notice must clear after a successful sync, alerts=%q", got)
			}
		})
	}
}

func hasTextContaining(tt *ui.Tester, sub string) bool {
	for _, text := range tt.Texts() {
		if strings.Contains(text, sub) {
			return true
		}
	}
	return false
}

func TestSyncNoticeNamesOnlyActionsTheAccountCanPerform(t *testing.T) {
	roCaps := domainaccount.NewCapabilities(domainaccount.MailCapabilities{}, domainaccount.CalendarCapabilities{})
	deleteOnly := domainaccount.NewCapabilities(
		domainaccount.NewMailCapabilities(domainaccount.MailActionDelete),
		domainaccount.CalendarCapabilities{},
	)
	cases := []struct {
		name      string
		caps      domainaccount.Capabilities
		present   []string
		forbidden []string
	}{
		{
			name:    "full access keeps the action list",
			caps:    allMailCapabilities(),
			present: []string{"read state", "follow-up flags", "copying", "moving", "archiving", "deleting"},
		},
		{
			name:      "delete only names deleting alone",
			caps:      deleteOnly,
			present:   []string{"deleting"},
			forbidden: []string{"read state", "follow-up flags", "copying", "moving", "archiving"},
		},
		{
			name:      "read only gets neutral copy",
			caps:      roCaps,
			present:   []string{"Sync mail"},
			forbidden: []string{"read state", "follow-up flags", "copying", "moving", "archiving", "deleting"},
		},
	}
	for _, tc := range cases {
		for _, scenario := range []string{"sync failed", "folder needs sync"} {
			t.Run(tc.name+"/"+scenario, func(t *testing.T) {
				h := newMailTestHarness(t, tc.caps)
				msg := makeTestMessage(h.inboxRef, "m1", "Alice", "alice@example.test", "Notice copy", "Preview",
					h.now.Add(-time.Hour), domainmail.ReadStateRead, domainshared.None[domainmail.FollowUpFlagStatus]())
				h.cache.SeedMessage(msg, domainshared.Some(domainmail.NewMessageBody(domainmail.BodyTypeText, "Body")))
				tt := ui.NewTester(h.renderShell, 1280, 800)
				defer h.view.Close()
				h.waitSynced(t, tt)
				if err := tt.Click("Alice <alice@example.test>. Notice copy"); err != nil {
					t.Fatalf("select message: %v", err)
				}
				waitMailUntil(t, tt, func() bool { return tt.HasText("Body") }, "message opened")

				if scenario == "sync failed" {
					failSync(t, h, tt)
				} else {
					h.view.folderWriteSyncReq = true
					tt.Frame()
				}

				alerts := alertNames(tt)
				if len(alerts) != 1 {
					t.Fatalf("want exactly one alert, got %q", alerts)
				}
				text := alerts[0]
				for _, want := range tc.present {
					if !strings.Contains(text, want) {
						t.Errorf("notice %q should mention %q", text, want)
					}
				}
				for _, bad := range tc.forbidden {
					if strings.Contains(text, bad) {
						t.Errorf("notice %q must not mention %q", text, bad)
					}
				}
				if _, ok := tt.AccessByRole(ui.RoleButton, "Sync mail"); !ok {
					t.Errorf("notice needs a Sync mail action; texts=%q", tt.Texts())
				}
			})
		}
	}
}

func TestFirstSyncFailureShowsOneNotice(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	tt := ui.NewTester(h.renderShell, 1280, 800)
	defer h.view.Close()
	h.waitSynced(t, tt)
	h.view.writeRecovery = recoveryInitialSyncRequired
	failSync(t, h, tt)

	alerts := alertNames(tt)
	if len(alerts) != 1 || !strings.Contains(alerts[0], syncFailureWant) {
		t.Fatalf("the failed first sync should show only the failure notice, got %q", alerts)
	}
}
