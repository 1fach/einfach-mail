package mail

import (
	"context"

	appmail "einfach-mail/internal/application/mail"
)

// DesktopNotifier shows new-mail notifications on the desktop. The host
// implements it; a nil notifier in Options shows none.
type DesktopNotifier interface {
	// Supported reports whether the desktop can show notifications.
	Supported() bool
	// Notify shows n, and may block until the desktop accepts it or ctx ends.
	// The view calls it off the UI thread and ignores its error: a missed
	// notification is not a mail failure.
	Notify(ctx context.Context, n appmail.NewMailNotification) error
	// ClearAll removes the notifications the app showed.
	ClearAll()
}
