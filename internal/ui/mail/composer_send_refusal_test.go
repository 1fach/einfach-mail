package mail

import (
	"strings"
	"testing"

	appaccount "einfach-mail/internal/application/account"
	appmail "einfach-mail/internal/application/mail"
	domainmail "einfach-mail/internal/domain/mail"
)

// A refused send reads the same in every way a message is sent. Only a missing permission
// offers the permission review, and none of them leaves the composer.
func TestRefusedSendSaysWhyAndOffersReviewOnlyForAMissingPermission(t *testing.T) {
	const review = "Review Microsoft send permission…"
	for _, tc := range []struct {
		name       string
		err        error
		want       string
		wantReview bool
	}{
		{"missing permission", appmail.ErrSendPermissionRequired,
			"The mail service denied send permission. Review the permission, then press Send again.", true},
		{"blocked account", appmail.ErrSendBlocked,
			"Microsoft is not letting this account send right now. Nothing was sent. Sign in to Outlook on the web to check.", false},
		{"unknown refusal", appmail.ErrSendRefused,
			"Microsoft refused to send this message for a reason Einfach Mail does not know. Nothing was sent.", false},
	} {
		for _, opener := range composerOpeners() {
			t.Run(tc.name+"/"+opener.name, func(t *testing.T) {
				h, tt := openSeededMessage(t, allMailCapabilities())
				fail := func() error { return tc.err }
				switch opener.name {
				case "reply all", "forward":
					h.provider.SendDraftFn = fail
				default:
					h.provider.SendFn = fail
				}
				label := opener.open(t, h, tt)
				if err := tt.Click(label); err != nil {
					t.Fatalf("submit: %v", err)
				}
				waitMailUntil(t, tt, func() bool { return tt.HasText(tc.want) }, "the reason for the refusal")
				for _, text := range tt.Texts() {
					if strings.Contains(text, "Forward could not be prepared") && !tc.wantReview {
						t.Errorf("a refusal says nothing was sent once, without the forward prefix: %q", text)
					}
				}
				if got := tt.HasText(review); got != tc.wantReview {
					t.Errorf("permission review shown = %v, want %v; texts=%q", got, tc.wantReview, tt.Texts())
				}
				if h.view.composer == nil || h.view.composer.inFlight {
					t.Error("the message must stay in an idle composer after a definite refusal")
				}
			})
		}
	}
}

func TestPendingSendCopyNamesTheRefusalOfAStatusThatCouldNotBeCleared(t *testing.T) {
	t.Parallel()
	got, action := pendingSendCopy(appaccount.ProviderMicrosoftGraph, domainmail.PendingSend{}, certaintyRejected, appmail.ErrSendBlocked)
	want := "Microsoft is not letting this account send right now. Nothing was sent. Sign in to Outlook on the web to check. Its status could not be cleared."
	if got != want || action != "Clear status" {
		t.Errorf("pendingSendCopy = (%q, %q), want (%q, %q)", got, action, want, "Clear status")
	}
}
