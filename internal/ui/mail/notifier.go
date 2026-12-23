package mail

import (
	"context"

	appmail "einfach-mail/internal/application/mail"
)

// DesktopNotifier is implemented by the host. A nil notifier in Options shows
// no notifications.
type DesktopNotifier interface {
	Supported() bool
	// Notify may block until the desktop accepts n or ctx ends. The view calls
	// it off the UI thread and ignores its error: a missed notification is not
	// a mail failure.
	Notify(ctx context.Context, n appmail.NewMailNotification) error
	ClearAll()
}
