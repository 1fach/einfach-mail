package mail_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"einfach-mail/internal/application/applicationtest"
	appmail "einfach-mail/internal/application/mail"
	domainmail "einfach-mail/internal/domain/mail"
)

func (f *mailFixture) replyQuoteStatus() appmail.ReplyQuoteStatus {
	return f.workflow.LoadReplyQuoteStatus(context.Background(), domainmail.NewReplySource(f.inbox, f.message))
}

func TestReplyQuoteStatusSaysWhatTheSendQuotes(t *testing.T) {
	t.Parallel()
	const mebibyte = 1024 * 1024
	for _, tc := range []struct {
		name string
		body domainmail.MessageBody
		want appmail.ReplyQuoteStatus
		cut  bool
	}{
		{"short plain text", domainmail.NewMessageBody(domainmail.BodyTypeText, "first line\nsecond line"), appmail.ReplyQuoteAdded, false},
		{"hostile html", domainmail.NewMessageBody(domainmail.BodyTypeHTML, hostileOriginal), appmail.ReplyQuoteAdded, false},
		{"empty plain text", domainmail.NewMessageBody(domainmail.BodyTypeText, ""), appmail.ReplyQuoteAdded, false},
		{"plain text over the quote budget", domainmail.NewMessageBody(domainmail.BodyTypeText, strings.Repeat("line of the original\n", mebibyte/10)), appmail.ReplyQuoteShortened, true},
		{"html over the display limit", domainmail.NewMessageBody(domainmail.BodyTypeHTML, strings.Repeat("<p>line of the original</p>\n", 9*mebibyte/28)), appmail.ReplyQuoteShortened, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newMailFixture(t).synced(t)
			f.cacheOriginal(t, tc.body, domainmail.MessageRecipients{})

			if got := f.replyQuoteStatus(); got != tc.want {
				t.Fatalf("status = %v, want %v", got, tc.want)
			}

			// The send marks a cut original with the marker, and only then.
			if _, err := reply(f, "reply", domainmail.NewPlainOutgoingBody("typed")); err != nil {
				t.Fatal(err)
			}
			if cut := strings.HasSuffix(onlySent(t, f).PlainText(), "[…]"); cut != tc.cut {
				t.Errorf("the send cut the original = %v, the status said %v", cut, tc.want)
			}
		})
	}
}

func TestReplyQuoteStatusIsUnreadableWhenTheCacheCannotGiveTheMessage(t *testing.T) {
	t.Parallel()
	t.Run("not cached", func(t *testing.T) {
		t.Parallel()
		f := newMailFixture(t).synced(t)
		got := f.workflow.LoadReplyQuoteStatus(context.Background(),
			domainmail.NewReplySource(f.inbox, applicationtest.MessageID("elsewhere")))
		if got != appmail.ReplyQuoteUnreadable {
			t.Errorf("status = %v, want unreadable", got)
		}
	})
	t.Run("cache failure", func(t *testing.T) {
		t.Parallel()
		f := newMailFixture(t).synced(t)
		f.cacheOriginal(t, domainmail.NewMessageBody(domainmail.BodyTypeText, "text"), domainmail.MessageRecipients{})
		f.cache.Fail("ReadMessage", errors.New("cache unavailable"))
		if got := f.replyQuoteStatus(); got != appmail.ReplyQuoteUnreadable {
			t.Errorf("status = %v, want unreadable", got)
		}
	})
	t.Run("another account", func(t *testing.T) {
		t.Parallel()
		f := newMailFixture(t).synced(t)
		f.cacheOriginal(t, domainmail.NewMessageBody(domainmail.BodyTypeText, "text"), domainmail.MessageRecipients{})
		// A workflow of another account does not read this account's cache.
		other := appmail.NewMailWorkflow(applicationtest.AccountID("other"), f.provider, f.cache, f.reservations, f.recovery)
		source := domainmail.NewReplySource(f.inbox, f.message)
		if got := other.LoadReplyQuoteStatus(context.Background(), source); got != appmail.ReplyQuoteUnreadable {
			t.Errorf("status = %v, want unreadable", got)
		}
	})
}

// A body that is not cached is not fetched to answer. The send fetches it, so
// the line says the original is added.
func TestReplyQuoteStatusOfAnUncachedBodyMakesNoRequestAndStoresNothing(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)

	if got := f.replyQuoteStatus(); got != appmail.ReplyQuoteAdded {
		t.Fatalf("status = %v, want added", got)
	}
	if calls := f.provider.Calls(); slices.Contains(calls, "FetchMessageContent") {
		t.Errorf("provider calls = %v, want no content request", calls)
	}
	cached, _, err := f.cache.ReadMessage(context.Background(), f.inbox, f.message)
	if err != nil {
		t.Fatal(err)
	}
	if _, stored := cached.Content.Get(); stored {
		t.Error("the status stored a body")
	}
}

// Reading the status changes nothing and holds nothing. A reserved account or
// folder does not delay it, and it leaves no marker.
func TestReplyQuoteStatusNeverReservesWritesOrMarks(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	f.cacheOriginal(t, domainmail.NewMessageBody(domainmail.BodyTypeText, "text"), domainmail.MessageRecipients{})
	held, err := f.reservations.ReserveAccount(f.account)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	before := len(f.provider.Calls())

	if got := f.replyQuoteStatus(); got != appmail.ReplyQuoteAdded {
		t.Fatalf("status = %v, want added", got)
	}
	if _, marked := f.cache.Pending(); marked || f.cache.WriteMarker(f.inbox) {
		t.Error("the status left a marker")
	}
	if after := len(f.provider.Calls()); after != before {
		t.Errorf("the status made %d provider calls", after-before)
	}
}
