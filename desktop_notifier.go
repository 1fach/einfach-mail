package main

import (
	"context"
	"errors"
	"sync"

	"github.com/egoist/mygo"

	appmail "einfach-mail/internal/application/mail"
	uimail "einfach-mail/internal/ui/mail"
)

// errNotificationsUnavailable means the desktop cannot show notifications now:
// the app has not started its event loop, it is quitting, or the session has
// no notification service.
var errNotificationsUnavailable = errors.New("desktop notifications unavailable")

// notificationBackend is the desktop notification service.
type notificationBackend interface {
	Supported() bool
	Show(ctx context.Context, n appmail.NewMailNotification, onClick func()) error
	ClearAll()
}

// desktopNotifier shows new-mail notifications through MyGo's
// org.freedesktop.Notifications support.
//
// MyGo panics when a notification call runs before App.Run, so the notifier
// does nothing until markReady, which the app calls from App.WhenReady, and
// nothing again after close, which it calls as the app quits.
type desktopNotifier struct {
	backend  notificationBackend
	openMail func()

	mu     sync.Mutex
	ready  bool
	closed bool
}

var _ uimail.DesktopNotifier = (*desktopNotifier)(nil)

// newDesktopNotifier returns a notifier on MyGo. openMail runs on the main
// thread when the user clicks a notification.
func newDesktopNotifier(openMail func()) *desktopNotifier {
	return newDesktopNotifierWith(mygoNotifications{}, openMail)
}

func newDesktopNotifierWith(backend notificationBackend, openMail func()) *desktopNotifier {
	return &desktopNotifier{backend: backend, openMail: openMail}
}

// markReady lets the notifier call MyGo. Call it on the main thread from
// App.WhenReady. It has no effect after close.
func (d *desktopNotifier) markReady() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.ready = true
}

// close stops the notifier for good; call it from App.OnWillQuit.
func (d *desktopNotifier) close() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.closed = true
}

func (d *desktopNotifier) usable() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.ready && !d.closed
}

// Supported implements uimail.DesktopNotifier.
func (d *desktopNotifier) Supported() bool { return d.usable() && d.backend.Supported() }

// Notify implements uimail.DesktopNotifier.
func (d *desktopNotifier) Notify(ctx context.Context, n appmail.NewMailNotification) error {
	if !d.usable() {
		return errNotificationsUnavailable
	}
	return d.backend.Show(ctx, n, d.openMail)
}

// ClearAll implements uimail.DesktopNotifier.
func (d *desktopNotifier) ClearAll() {
	if d.usable() {
		d.backend.ClearAll()
	}
}

// mygoNotifications is the notificationBackend on MyGo.
type mygoNotifications struct{}

func (mygoNotifications) Supported() bool { return mygo.NotificationsSupported() }

func (mygoNotifications) Show(ctx context.Context, n appmail.NewMailNotification, onClick func()) error {
	notification := mygo.NewNotification(mygo.NotificationOptions{ID: n.ID, Title: n.Title, Body: n.Body})
	notification.OnClick(onClick)
	return notification.ShowContext(ctx)
}

func (mygoNotifications) ClearAll() { mygo.ClearNotifications() }
