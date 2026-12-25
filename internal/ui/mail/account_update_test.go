package mail

import (
	"testing"

	"github.com/egoist/mygo/ui"

	appaccount "einfach-mail/internal/application/account"
	appmail "einfach-mail/internal/application/mail"
	domainaccount "einfach-mail/internal/domain/account"
	domainshared "einfach-mail/internal/domain/shared"
)

const reviewSendAction = "Review Microsoft send permission…"

// reviewedName marks the account a review handed to the view. Graph returns the
// same capabilities after a real review, so the name is the only thing that changes.
const reviewedName = "Ada Reviewed"

// grantedAccount is the account of h after a review: the same identifier and the
// same capabilities, review offer included, under another display name.
func grantedAccount(t *testing.T, h *mailTestHarness) appaccount.ConnectedAccount {
	t.Helper()
	profile := h.account.Profile
	granted, err := domainaccount.NewProfile(profile.ID(), domainaccount.Identity{
		DisplayName:       reviewedName,
		MailboxAddress:    "ada@example.test",
		UserPrincipalName: profile.UserPrincipalName(),
	}, profile.Capabilities())
	if err != nil {
		t.Fatalf("granted profile: %v", err)
	}
	return appaccount.ConnectedAccount{Profile: granted, ProviderKind: h.account.ProviderKind}
}

// tookTheReview reports whether the view holds the account a review handed over.
func tookTheReview(h *mailTestHarness) bool {
	return h.view.account.Profile.DisplayName() == reviewedName
}

// typeMessage fills the open composer through the fields of tt.
func typeMessage(t *testing.T, tt *ui.Tester) {
	t.Helper()
	for _, field := range []struct{ label, text string }{
		{"To", "bob@example.test"}, {"Subject", "Synthetic plan"}, {"Message", "Alpha beta"},
	} {
		click(t, tt, field.label)
		tt.Type(field.text)
	}
	tt.Frame()
}

func fieldValue(t *testing.T, tt *ui.Tester, name string) string {
	t.Helper()
	info, ok := tt.AccessNamed(name)
	if !ok {
		t.Fatalf("no field %q; texts=%q", name, tt.Texts())
	}
	return info.Value
}

func assertMessageIntact(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if got := fieldValue(t, tt, "Subject"); got != "Synthetic plan" {
		t.Errorf("subject = %q", got)
	}
	if got := fieldValue(t, tt, "Message"); got != "Alpha beta" {
		t.Errorf("body = %q", got)
	}
	if !tt.HasText("bob@example.test") {
		t.Errorf("the recipient is gone; texts=%q", tt.Texts())
	}
}

func assertSendReady(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if tt.HasText(reviewSendAction) || tt.HasText("The mail service denied send permission.") {
		t.Errorf("the permission notice is still there; texts=%q", tt.Texts())
	}
	if send, ok := tt.AccessNamed("Send"); !ok || send.Disabled {
		t.Errorf("Send = %+v (found %v), want it enabled", send, ok)
	}
}

func TestReviewingSendPermissionKeepsTheInlineMessageAndSendsAfterIt(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	h.provider.SendFn = func() error { return appmail.ErrSendPermissionRequired }
	tt := newTester(t, h.renderShell, 1280, 800)
	defer h.view.Close()
	h.waitSynced(t, tt)

	click(t, tt, "New mail")
	typeMessage(t, tt)
	click(t, tt, "Send")
	waitMailUntil(t, tt, func() bool { return tt.HasText(reviewSendAction) }, "the send permission notice")

	click(t, tt, reviewSendAction)
	if reqs := h.permissionRequests(); len(reqs) != 1 || reqs[0] != appaccount.PermissionSendMail {
		t.Fatalf("permission requests = %v, want [PermissionSendMail]", reqs)
	}
	if h.view.composer == nil || !h.view.HasUnsavedComposer() {
		t.Fatal("asking for the review dropped the message")
	}
	assertMessageIntact(t, tt)

	h.view.SetAccount(grantedAccount(t, h))
	waitMailUntil(t, tt, func() bool { return !tt.HasText(reviewSendAction) }, "the notice to go")
	assertMessageIntact(t, tt)
	assertSendReady(t, tt)

	h.provider.SendFn = nil
	click(t, tt, "Send")
	waitMailUntil(t, tt, func() bool { return tt.HasText("Message sent.") }, "the message to send")
}

func TestReviewingSendPermissionKeepsTheComposeWindowAndSendsAfterIt(t *testing.T) {
	h := newPopoutHarness(t)
	// The harness rebuilds the view without the host's review hook.
	h.view.opts.RequestPermission = func(req appaccount.PermissionRequest) {
		h.permMu.Lock()
		h.permReqs = append(h.permReqs, req)
		h.permMu.Unlock()
	}
	h.provider.SendFn = func() error { return appmail.ErrSendPermissionRequired }
	click(t, h.tt, "New mail")
	typeMessage(t, h.tt)
	click(t, h.tt, popOutLabel)
	win := h.host.only()
	wt := win.tester()
	click(t, wt, "Send")
	waitMailUntil(t, wt, func() bool { return wt.HasText(reviewSendAction) }, "the notice in the window")

	click(t, wt, reviewSendAction)
	if reqs := h.permissionRequests(); len(reqs) != 1 || reqs[0] != appaccount.PermissionSendMail {
		t.Fatalf("permission requests = %v, want [PermissionSendMail]", reqs)
	}
	if win.closed || h.view.composer == nil || h.view.composerWindow == nil {
		t.Fatalf("asking for the review closed the compose window: closed %v", win.closed)
	}
	assertMessageIntact(t, wt)

	h.view.SetAccount(grantedAccount(t, h.mailTestHarness))
	waitMailUntil(t, wt, func() bool { return !wt.HasText(reviewSendAction) }, "the notice to go")
	if win.closed {
		t.Fatal("the review closed the compose window")
	}
	assertMessageIntact(t, wt)
	assertSendReady(t, wt)

	h.provider.SendFn = nil
	click(t, wt, "Send")
	waitMailUntil(t, wt, func() bool { return wt.HasText("Message sent.") }, "the message to send")
}

func TestAnAccountUpdateClearsOnlyTheSendPermissionNotice(t *testing.T) {
	for name, tc := range map[string]struct {
		status composerStatus
		want   composerStatus
	}{
		"permission needed": {composerPermissionRequired, composerEditing},
		"provider failed":   {composerProviderFailed, composerProviderFailed},
		"sent":              {composerAccepted, composerAccepted},
	} {
		t.Run(name, func(t *testing.T) {
			h := newMailTestHarness(t, allMailCapabilities())
			tt := newTester(t, h.renderShell, 1280, 800)
			defer h.view.Close()
			h.waitSynced(t, tt)
			click(t, tt, "New mail")
			h.view.commit(func() {
				h.view.composer.status = tc.status
				h.view.composer.statusErr = appmail.ErrSendPermissionRequired
			})

			h.view.SetAccount(grantedAccount(t, h))

			if got := h.view.composer.status; got != tc.want {
				t.Errorf("status = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestAnAccountUpdateOfAnotherAccountIsNotTaken(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	tt := newTester(t, h.renderShell, 1280, 800)
	defer h.view.Close()
	h.waitSynced(t, tt)

	other := grantedAccount(t, h)
	otherID, err := domainshared.NewAccountID("another-account")
	if err != nil {
		t.Fatal(err)
	}
	profile, err := domainaccount.NewProfile(otherID, domainaccount.Identity{DisplayName: "Other"}, other.Profile.Capabilities())
	if err != nil {
		t.Fatal(err)
	}
	other.Profile = profile
	h.view.SetAccount(other)

	if h.view.account.Profile.ID() != h.account.Profile.ID() {
		t.Error("the view took an account with another identifier")
	}
}

func TestAnAccountUpdateOfAClosedViewIsNotTaken(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	tt := newTester(t, h.renderShell, 1280, 800)
	h.waitSynced(t, tt)
	h.view.Close()

	h.view.SetAccount(grantedAccount(t, h))

	if tookTheReview(h) {
		t.Error("a closed view took the account")
	}
}

func TestAnAccountUpdateSyncsAVisibleViewOnce(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	tt := newTester(t, h.renderShell, 1280, 800)
	defer h.view.Close()
	h.waitSynced(t, tt)
	before := countCalls(h, "FolderDelta")

	h.view.SetAccount(grantedAccount(t, h))
	waitMailUntil(t, tt, func() bool { return h.view.syncStatus == syncUpToDate && !h.view.syncTaskActive }, "the sync after the update")

	if !tookTheReview(h) {
		t.Error("the view did not take the account")
	}
	if got := countCalls(h, "FolderDelta") - before; got != 1 {
		t.Errorf("sync starts after the update = %d, want 1", got)
	}
}

func TestAnAccountUpdateOfAHiddenViewSyncsOnlyOnShow(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	tt := newTester(t, h.renderShell, 1280, 800)
	defer h.view.Close()
	h.waitSynced(t, tt)
	h.view.Hide()
	before := countCalls(h, "FolderDelta")

	h.view.SetAccount(grantedAccount(t, h))
	tt.Frame()

	if !tookTheReview(h) {
		t.Error("the hidden view did not take the account")
	}
	if got := countCalls(h, "FolderDelta") - before; got != 0 || h.view.syncStatus.isActive() {
		t.Fatalf("a hidden view synced: starts %d, status %v", got, h.view.syncStatus)
	}

	h.view.Show("")
	waitMailUntil(t, tt, func() bool { return countCalls(h, "FolderDelta")-before == 1 }, "the sync that was due")
}

func TestAnAccountUpdateKeepsTheAttachmentsAndTheUndoOfTheOpenMessage(t *testing.T) {
	h := newMailTestHarness(t, mailCapsWithAttachmentsAndDrafts())
	files := newFakeUIAttachmentFiles()
	files.picked = []SelectedLocalFile{{Path: "/synthetic/plan.pdf", Name: "plan.pdf", ContentType: "application/pdf", Size: 10}}
	h.view.opts.AttachmentFiles = files
	tt := newTester(t, h.renderShell, 1280, 800)
	defer h.view.Close()
	h.waitSynced(t, tt)

	click(t, tt, "New mail")
	typeMessage(t, tt)
	click(t, tt, "Attach file…")
	waitMailUntil(t, tt, func() bool { return tt.HasText("plan.pdf") }, "the attachment")

	h.view.SetAccount(grantedAccount(t, h))
	tt.Frame()

	assertMessageIntact(t, tt)
	if !tt.HasText("plan.pdf") {
		t.Errorf("the attachment is gone; texts=%q", tt.Texts())
	}
	click(t, tt, "Message")
	tt.Key(ui.Cmd, ui.KeyZ)
	tt.Frame()
	if got := fieldValue(t, tt, "Message"); got == "Alpha beta" {
		t.Error("undo did nothing after the update")
	}
}
