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
		{"full mailbox", appmail.ErrMailboxFull,
			"The mailbox is full. Nothing was sent. Make room, then send again.", false},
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
	for _, tc := range []struct {
		name     string
		provider appaccount.ProviderKind
		err      error
		want     string
	}{
		{"graph block", appaccount.ProviderMicrosoftGraph, appmail.ErrSendBlocked,
			"Microsoft is not letting this account send right now. Nothing was sent. Sign in to Outlook on the web to check. The status of the message could not be cleared."},
		{"exchange block", appaccount.ProviderExchangeEws, appmail.ErrSendBlocked,
			"The mail server is not letting this account send right now. Nothing was sent. Ask whoever runs your mail. The status of the message could not be cleared."},
		{"exchange unknown refusal", appaccount.ProviderExchangeEws, appmail.ErrSendRefused,
			"The mail server refused to send this message for a reason Einfach Mail does not know. Nothing was sent. The status of the message could not be cleared."},
		{"full mailbox", appaccount.ProviderExchangeEws, appmail.ErrMailboxFull,
			"The mailbox is full. Nothing was sent. Make room, then send again. The status of the message could not be cleared."},
	} {
		got, action := pendingSendCopy(tc.provider, domainmail.PendingSend{}, certaintyRejected, tc.err)
		if got != tc.want || action != "Clear status" {
			t.Errorf("%s: pendingSendCopy = (%q, %q), want (%q, %q)", tc.name, got, action, tc.want, "Clear status")
		}
	}
}

// A draft save refused for a full mailbox keeps the edits where they are.
func TestDraftSaveRefusedForAFullMailboxSaysSo(t *testing.T) {
	t.Parallel()
	const want = "The mailbox is full. Your edits remain in this composer."
	if got := draftErrorMessage(appmail.ErrMailboxFull, "fallback"); got != want {
		t.Errorf("draftErrorMessage = %q, want %q", got, want)
	}
	if got := draftErrorMessage(appmail.ErrDraftSaveRejected, "fallback"); got == want {
		t.Errorf("a plain rejection read as a full mailbox: %q", got)
	}
}
