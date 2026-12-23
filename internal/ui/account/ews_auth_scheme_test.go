package account

import (
	"testing"

	"github.com/egoist/mygo/ui"

	appaccount "einfach-mail/internal/application/account"
)

func TestEwsFormDefaultsToBasicAuth(t *testing.T) {
	view, tt := openEwsForm(t, &fakeProvider{})
	if got := view.ewsForm.AuthScheme; got != appaccount.EwsAuthBasic {
		t.Fatalf("default auth scheme = %v, want Basic", got)
	}
	basic, ok := tt.AccessByRole(ui.RoleRadio, "Basic")
	if !ok || !basic.Checked {
		t.Fatalf("Basic segment = %+v (ok=%t), want present and selected", basic, ok)
	}
}

func TestEwsAuthSchemeIsAPillSegmentedOrderedBasicNTLMBearerOnItsOwnRow(t *testing.T) {
	_, tt := openEwsForm(t, &fakeProvider{})
	group, ok := tt.AccessByRole(ui.RoleRadioGroup, "Auth scheme")
	if !ok {
		t.Fatalf("missing the Auth scheme segmented control; texts %q", tt.Texts())
	}
	var prev float32 = -1
	for _, label := range []string{"Basic", "NTLM", "Bearer"} {
		seg, ok := tt.AccessByRole(ui.RoleRadio, label)
		if !ok {
			t.Fatalf("missing %s segment", label)
		}
		if seg.Bounds.X <= prev {
			t.Fatalf("%s segment at x=%v follows a segment at x=%v: want Basic, NTLM, Bearer from the start", label, seg.Bounds.X, prev)
		}
		prev = seg.Bounds.X
		if seg.Bounds.Y < group.Bounds.Y || seg.Bounds.Y+seg.Bounds.H > group.Bounds.Y+group.Bounds.H {
			t.Fatalf("%s segment %+v is outside its track %+v", label, seg.Bounds, group.Bounds)
		}
	}
	mailbox, _ := tt.AccessByRole(ui.RoleTextField, "Mailbox address")
	username, _ := tt.AccessByRole(ui.RoleTextField, "Username")
	if group.Bounds.Y <= mailbox.Bounds.Y || group.Bounds.Y+group.Bounds.H > username.Bounds.Y {
		t.Fatalf("auth scheme %+v is not a row between the mailbox %+v and username %+v rows", group.Bounds, mailbox.Bounds, username.Bounds)
	}
}

func TestEwsAuthSchemeSegmentsWriteTheChoiceToTheForm(t *testing.T) {
	view, tt := openEwsForm(t, &fakeProvider{})
	for _, tc := range []struct {
		label string
		want  appaccount.EwsAuthScheme
	}{
		{"NTLM", appaccount.EwsAuthNTLM},
		{"Bearer", appaccount.EwsAuthBearer},
		{"Basic", appaccount.EwsAuthBasic},
	} {
		if err := tt.Click(tc.label); err != nil {
			t.Fatalf("click %s: %v", tc.label, err)
		}
		tt.Frame()
		if got := view.ewsForm.AuthScheme; got != tc.want {
			t.Fatalf("after %s the form's scheme = %v, want %v", tc.label, got, tc.want)
		}
		if seg, _ := tt.AccessByRole(ui.RoleRadio, tc.label); !seg.Checked {
			t.Fatalf("%s segment is not selected after choosing it", tc.label)
		}
	}
}

func TestEwsFormIsAnInsetGroupWithOneRowPerField(t *testing.T) {
	_, tt := openEwsForm(t, &fakeProvider{})
	if _, ok := tt.AccessByRole(ui.RoleGroup, "Exchange Server"); !ok {
		t.Fatalf("missing the Exchange Server inset group; texts %q", tt.Texts())
	}
	for _, name := range []string{"Mailbox address", "Username", "Password", "Mail server (optional)"} {
		if _, ok := tt.AccessByRole(ui.RoleTextField, name); !ok {
			t.Fatalf("missing the %s field", name)
		}
	}
	if !tt.HasText("Advanced") {
		t.Fatal("missing the Advanced section")
	}
}

func TestEwsAuthSchemeSegmentsAreDisabledWhileTheFormIsBusy(t *testing.T) {
	view, tt := openEwsForm(t, &fakeProvider{})
	view.commit(func() { view.busy = true })
	tt.Frame()
	for _, label := range []string{"Basic", "NTLM", "Bearer"} {
		seg, ok := tt.AccessByRole(ui.RoleRadio, label)
		if !ok || !seg.Disabled {
			t.Fatalf("%s segment = %+v (ok=%t), want disabled while busy", label, seg, ok)
		}
	}
}
