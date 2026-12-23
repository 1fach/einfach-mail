package app

import (
	"context"
	"errors"
	"sync"

	"github.com/egoist/mygo"

	appmail "einfach-mail/internal/application/mail"
	uimail "einfach-mail/internal/ui/mail"
)

// errNotificationsUnavailable means the event loop has not started, the app is
// quitting, or the session has no notification service.
var errNotificationsUnavailable = errors.New("desktop notifications unavailable")

type notificationBackend interface {
	Supported() bool
	Show(ctx context.Context, n appmail.NewMailNotification, onClick func()) error
	ClearAll()
}

// desktopNotifier does nothing before markReady and after close, because MyGo
// panics on a notification call before App.Run.
type desktopNotifier struct {
	backend  notificationBackend
	openMail func()

	mu     sync.Mutex
	ready  bool
	closed bool
}

var _ uimail.DesktopNotifier = (*desktopNotifier)(nil)

// newDesktopNotifier runs openMail on the main thread when a notification is
// clicked.
func newDesktopNotifier(openMail func()) *desktopNotifier {
	return newDesktopNotifierWith(mygoNotifications{}, openMail)
}

func newDesktopNotifierWith(backend notificationBackend, openMail func()) *desktopNotifier {
	return &desktopNotifier{backend: backend, openMail: openMail}
}

// markReady must be called on the main thread, from App.WhenReady. It has no
// effect after close.
func (d *desktopNotifier) markReady() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.ready = true
}

// close is permanent. Call it from App.OnWillQuit.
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

func (d *desktopNotifier) Supported() bool { return d.usable() && d.backend.Supported() }

func (d *desktopNotifier) Notify(ctx context.Context, n appmail.NewMailNotification) error {
	if !d.usable() {
		return errNotificationsUnavailable
	}
	return d.backend.Show(ctx, n, d.openMail)
}

func (d *desktopNotifier) ClearAll() {
	if d.usable() {
		d.backend.ClearAll()
	}
}

type mygoNotifications struct{}

func (mygoNotifications) Supported() bool { return mygo.NotificationsSupported() }

func (mygoNotifications) Show(ctx context.Context, n appmail.NewMailNotification, onClick func()) error {
	notification := mygo.NewNotification(mygo.NotificationOptions{ID: n.ID, Title: n.Title, Body: n.Body})
	notification.OnClick(onClick)
	return notification.ShowContext(ctx)
}

func (mygoNotifications) ClearAll() { mygo.ClearNotifications() }
