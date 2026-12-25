package account

import (
	"errors"
	"testing"

	appaccount "einfach-mail/internal/application/account"
)

// The workspace hands its panes the account a review ended with. A review that
// fails or is cancelled ends with no account, so the hook never runs for it.
func TestAPermissionReviewTellsTheHostOnlyWhenItEndsWithTheAccount(t *testing.T) {
	for name, failure := range map[string]error{"succeeds": nil, "fails": errors.New("synthetic failure")} {
		t.Run(name, func(t *testing.T) {
			provider := &fakeProvider{reauthErr: failure}
			var updated []appaccount.ConnectedAccount
			view := NewView(Options{
				Services: Services{Workflow: appaccount.NewAccountWorkflow(provider), SessionFactory: &fakeRemover{}},
				Hooks: Hooks{OnAccountUpdated: func(acc appaccount.ConnectedAccount) {
					updated = append(updated, acc)
				}},
				SkipInitialRestore: true,
			})
			tt := newTester(t, renderAccount(view), 1000, 800)
			if err := tt.Click("Sign in to Microsoft 365"); err != nil {
				t.Fatalf("connect: %v", err)
			}
			waitUntil(t, tt, func() bool { return view.Status().Kind == StatusConnected }, "connected account")

			view.PreparePermissionReview(appaccount.PermissionSendMail)
			tt.Frame()
			if err := tt.Click("Continue to Microsoft"); err != nil {
				t.Fatalf("continue: %v", err)
			}
			waitUntil(t, tt, func() bool {
				kind := view.Status().Kind
				return kind == StatusConnected || kind == StatusReauthorizationFailed
			}, "the review to end")

			want := 1
			if failure != nil {
				want = 0
			}
			if len(updated) != want {
				t.Fatalf("the host heard %d times, want %d", len(updated), want)
			}
			if want == 1 && updated[0].Profile.ID() != view.Status().Account.Profile.ID() {
				t.Error("the host heard of another account")
			}
		})
	}
}
