package mail

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"sync"
	"unicode"

	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

// NotificationDetail is how much of a new message a desktop notification may
// show. The zero value is the private one, so an unset preference never puts
// a sender or subject on a locked screen.
type NotificationDetail int

const (
	// NotificationPrivate shows only that new mail arrived and how many.
	NotificationPrivate NotificationDetail = iota
	// NotificationSenderAndSubject names the sender and subject of one new
	// message. Several new messages still show only their count.
	NotificationSenderAndSubject
	// NotificationOff shows no notification.
	NotificationOff
)

func (d NotificationDetail) String() string {
	switch d {
	case NotificationPrivate:
		return "Private"
	case NotificationSenderAndSubject:
		return "SenderAndSubject"
	case NotificationOff:
		return "Off"
	default:
		return fmt.Sprintf("NotificationDetail(%d)", int(d))
	}
}

const (
	notificationTitle   = "New mail"
	noSubjectText       = "(No subject)"
	maxNotificationName = 100
	maxNotificationText = 160
	ellipsis            = '…'
)

// NewInboxMessage is an unread message a sync added to the Inbox.
type NewInboxMessage struct {
	Folder  domainmail.FolderReference
	Message domainmail.Message
}

// Format prints the redacted form for every verb.
func (NewInboxMessage) Format(state fmt.State, _ rune) {
	domainshared.WriteFormatted(state, "NewInboxMessage("+domainshared.Redacted+")")
}

// NewMailNotification is the text of one desktop notification.
//
// ID is opaque and the same for the same set of messages, so showing it again
// replaces the earlier notification instead of stacking.
type NewMailNotification struct {
	ID    string
	Title string
	Body  string
	Count int
}

// Format prints the redacted form for every verb; Title and Body can hold a
// sender and subject.
func (n NewMailNotification) Format(state fmt.State, _ rune) {
	domainshared.WriteFormatted(state, fmt.Sprintf("NewMailNotification{id: %s, count: %d}", n.ID, n.Count))
}

// BuildNewMailNotification returns the notification for messages a sync added
// to the Inbox, or false when mode is off or nothing arrived.
//
// Only a single message in NotificationSenderAndSubject mode shows its sender
// and subject, and no mode shows a body or preview. Provider text is
// untrusted: control and bidirectional override characters are dropped,
// whitespace collapses, and the result is length-capped.
func BuildNewMailNotification(
	accountID domainshared.AccountID,
	mode NotificationDetail,
	arrived []NewInboxMessage,
) (NewMailNotification, bool) {
	if mode == NotificationOff || len(arrived) == 0 {
		return NewMailNotification{}, false
	}
	notification := NewMailNotification{
		ID:    notificationID(accountID, arrived),
		Title: notificationTitle,
		Body:  countText(len(arrived)),
		Count: len(arrived),
	}
	if mode == NotificationSenderAndSubject && len(arrived) == 1 {
		metadata := arrived[0].Message.Metadata()
		notification.Title = notificationSender(metadata)
		subject, _ := metadata.Subject().Get()
		notification.Body = cleanNotificationText(subject, maxNotificationText, noSubjectText)
	}
	return notification, true
}

func countText(count int) string {
	if count == 1 {
		return "You have a new message in Inbox."
	}
	return fmt.Sprintf("You have %d new messages in Inbox.", count)
}

func notificationSender(metadata domainmail.MessageMetadata) string {
	mailbox, ok := metadata.Origin().From().Get()
	if !ok {
		mailbox, ok = metadata.Origin().Sender().Get()
	}
	if !ok {
		return notificationTitle
	}
	displayName, _ := mailbox.DisplayName().Get()
	if name := cleanNotificationText(displayName, maxNotificationName, ""); name != "" {
		return name
	}
	return cleanNotificationText(mailbox.Address(), maxNotificationName, notificationTitle)
}

// notificationID hashes the account and the sorted message IDs so the ID
// carries no mailbox data.
func notificationID(accountID domainshared.AccountID, arrived []NewInboxMessage) string {
	ids := make([]string, len(arrived))
	for index, message := range arrived {
		ids[index] = message.Message.ID().Value()
	}
	slices.Sort(ids)
	hash := sha256.New()
	hash.Write([]byte(accountID.Value()))
	for _, id := range ids {
		hash.Write([]byte{0})
		hash.Write([]byte(id))
	}
	return "new-mail-" + hex.EncodeToString(hash.Sum(nil))[:16]
}

// cleanNotificationText makes provider text safe for a notification daemon:
// whitespace runs become one space, control and bidirectional override
// characters and markup brackets are dropped, and text beyond limit runes
// ends in an ellipsis. It returns fallback when nothing printable remains.
func cleanNotificationText(text string, limit int, fallback string) string {
	var cleaned strings.Builder
	for _, r := range text {
		switch {
		case unicode.IsSpace(r):
			cleaned.WriteRune(' ')
		case unicode.IsControl(r), isBidiControl(r), r == '<', r == '>':
		default:
			cleaned.WriteRune(r)
		}
	}
	runes := []rune(strings.Join(strings.Fields(cleaned.String()), " "))
	if len(runes) == 0 {
		return fallback
	}
	if len(runes) > limit {
		runes = append(runes[:limit-1], ellipsis)
	}
	return string(runes)
}

func isBidiControl(r rune) bool {
	switch {
	case r >= 0x202A && r <= 0x202E, r >= 0x2066 && r <= 0x2069:
		return true
	default:
		return r == 0x200E || r == 0x200F || r == 0x061C
	}
}

// maxNotifiedMessages bounds the once-only ledger. A full ledger starts over,
// so a message that arrives again after that many others may notify again.
const maxNotifiedMessages = 4096

// notifiedMessages remembers which messages already produced a new-mail
// notification, so one that moves out of the Inbox and back does not repeat.
type notifiedMessages struct {
	mu  sync.Mutex
	ids map[domainshared.MessageID]struct{}
}

// claim reports whether id is new, and remembers it.
func (n *notifiedMessages) claim(id domainshared.MessageID) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	if _, seen := n.ids[id]; seen {
		return false
	}
	if n.ids == nil || len(n.ids) >= maxNotifiedMessages {
		n.ids = make(map[domainshared.MessageID]struct{})
	}
	n.ids[id] = struct{}{}
	return true
}

func (n *notifiedMessages) size() int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return len(n.ids)
}
