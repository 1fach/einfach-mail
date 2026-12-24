package account

import (
	"errors"
	"testing"

	"github.com/egoist/mygo/ui"

	appaccount "einfach-mail/internal/application/account"
)

const typedSecret = "synthetic-secret-1"

// exchangeFormWithSecret opens the Exchange form on a disconnected account and
// types a secret into its Password field.
func exchangeFormWithSecret(t *testing.T, provider *fakeProvider) (*View, *ui.Tester) {
	t.Helper()
	view := NewView(Options{
		Services: Services{
			Workflow:       appaccount.NewAccountWorkflow(provider),
			SessionFactory: &fakeRemover{},
		},
		SkipInitialRestore: true,
	})
	tt := newTester(t, renderAccount(view), 1000, 900)
	if err := tt.Click("Connect Exchange Server…"); err != nil {
		t.Fatalf("open the Exchange form: %v", err)
	}
	typeInto(t, tt, "Password", typedSecret)
	if view.ewsForm == nil || view.ewsForm.Password != typedSecret {
		t.Fatal("the typed password did not reach the form")
	}
	return view, tt
}

// secretHeld reports whether the view still keeps the typed secret, in the
// form's state or in its input.
func secretHeld(view *View) bool {
	f := view.ewsForm
	return f != nil && (f.Password != "" || f.inputs.password.Peek() != "")
}

func TestMicrosoft365SignInDropsAPasswordTypedInTheExchangeForm(t *testing.T) {
	for _, tc := range []struct {
		name     string
		provider func() *fakeProvider
		finish   func(*testing.T, *ui.Tester)
	}{
		{
			name: "while it runs and after a cancel",
			provider: func() *fakeProvider {
				return &fakeProvider{connectGate: make(chan struct{}), connectStarted: make(chan struct{}, 1)}
			},
			finish: func(t *testing.T, tt *ui.Tester) {
				if err := tt.Click("Cancel sign-in"); err != nil {
					t.Fatalf("cancel the sign-in: %v", err)
				}
			},
		},
		{
			name:     "after a failure",
			provider: func() *fakeProvider { return &fakeProvider{connectErr: errors.New("synthetic failure")} },
			finish:   func(*testing.T, *ui.Tester) {},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			provider := tc.provider()
			view, tt := exchangeFormWithSecret(t, provider)
			if err := tt.Click("Sign in to Microsoft 365"); err != nil {
				t.Fatalf("start the Microsoft 365 sign-in: %v", err)
			}
			if secretHeld(view) {
				t.Error("the password is still held while the Microsoft 365 sign-in runs")
			}
			if provider.connectStarted != nil {
				<-provider.connectStarted
				waitUntil(t, tt, func() bool { return tt.HasText("Cancel sign-in") }, "the sign-in is running")
			}
			tc.finish(t, tt)
			waitUntil(t, tt, func() bool { return view.Status().Kind == StatusFailed }, "the sign-in ended")
			if secretHeld(view) {
				t.Error("the password came back after the sign-in ended")
			}
			if err := tt.Click("Connect Exchange Server…"); err != nil {
				t.Fatalf("reopen the Exchange form: %v", err)
			}
			if secretHeld(view) {
				t.Error("a reopened form holds the old password")
			}
		})
	}
}

func TestEveryWayOutOfTheExchangeFormDropsTheSecret(t *testing.T) {
	t.Run("Cancel", func(t *testing.T) {
		view, tt := exchangeFormWithSecret(t, &fakeProvider{})
		if err := tt.Click("Cancel"); err != nil {
			t.Fatal(err)
		}
		if view.ewsForm != nil {
			t.Error("Cancel left the form open")
		}
	})
	t.Run("Bearer replaces the password field with a token", func(t *testing.T) {
		view, tt := exchangeFormWithSecret(t, &fakeProvider{})
		if err := tt.Click("Bearer"); err != nil {
			t.Fatal(err)
		}
		if secretHeld(view) {
			t.Error("a password typed under Basic stays in the field when the scheme becomes Bearer")
		}
	})
	t.Run("a token is dropped when the scheme goes back to a password", func(t *testing.T) {
		view, tt := exchangeFormWithSecret(t, &fakeProvider{})
		if err := tt.Click("Bearer"); err != nil {
			t.Fatal(err)
		}
		typeInto(t, tt, "Password", typedSecret)
		if err := tt.Click("NTLM"); err != nil {
			t.Fatal(err)
		}
		if secretHeld(view) {
			t.Error("a token typed under Bearer stays in the field when the scheme becomes NTLM")
		}
	})
	t.Run("Basic and NTLM keep one password", func(t *testing.T) {
		view, tt := exchangeFormWithSecret(t, &fakeProvider{})
		if err := tt.Click("NTLM"); err != nil {
			t.Fatal(err)
		}
		if !secretHeld(view) {
			t.Error("switching between password schemes dropped the password")
		}
	})
	t.Run("a connection that succeeds", func(t *testing.T) {
		view, tt := exchangeFormWithSecret(t, &fakeProvider{})
		if err := tt.Click("Bearer"); err != nil {
			t.Fatal(err)
		}
		typeInto(t, tt, "Password", typedSecret)
		typeInto(t, tt, "Mailbox address", "ada@example.test")
		if err := tt.Click("Advanced"); err != nil {
			t.Fatal(err)
		}
		settleAdvanced(tt)
		typeInto(t, tt, "Server URL (optional)", "https://ews.example.test/EWS/Exchange.asmx")
		if err := tt.Click("Connect"); err != nil {
			t.Fatal(err)
		}
		waitUntil(t, tt, func() bool { return view.Status().Kind == StatusConnected }, "connected")
		if view.ewsForm != nil {
			t.Error("the form is still held after a successful connection")
		}
	})
}
