package main

import (
	"context"
	"errors"
	"sync"
	"testing"

	appmail "einfach-mail/internal/application/mail"
	uimail "einfach-mail/internal/ui/mail"
)

var _ uimail.DesktopNotifier = (*desktopNotifier)(nil)

type fakeNotificationBackend struct {
	mu        sync.Mutex
	supported bool
	showErr   error
	shown     []appmail.NewMailNotification
	onClick   []func()
	cleared   int
}

func (f *fakeNotificationBackend) Supported() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.supported
}

func (f *fakeNotificationBackend) Show(_ context.Context, n appmail.NewMailNotification, onClick func()) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.shown = append(f.shown, n)
	f.onClick = append(f.onClick, onClick)
	return f.showErr
}

func (f *fakeNotificationBackend) ClearAll() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cleared++
}

func (f *fakeNotificationBackend) calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.shown) + f.cleared
}

func syntheticNotification() appmail.NewMailNotification {
	return appmail.NewMailNotification{ID: "new-mail-0123456789abcdef", Title: "New mail", Body: "You have a new message in Inbox.", Count: 1}
}

func TestDesktopNotifierBeforeReadyNeverTouchesMyGo(t *testing.T) {
	t.Parallel()
	backend := &fakeNotificationBackend{supported: true}
	notifier := newDesktopNotifierWith(backend, func() {})
	if notifier.Supported() {
		t.Fatal("Supported() before ready = true")
	}
	if err := notifier.Notify(context.Background(), syntheticNotification()); !errors.Is(err, errNotificationsUnavailable) {
		t.Fatalf("Notify before ready = %v, want errNotificationsUnavailable", err)
	}
	notifier.ClearAll()
	if backend.calls() != 0 {
		t.Fatal("the backend was used before the app was ready")
	}
}

func TestDesktopNotifierWithRealMyGoBackendIsSafeWithoutAppRun(t *testing.T) {
	t.Parallel()
	notifier := newDesktopNotifier(func() {})
	if notifier.Supported() {
		t.Fatal("Supported() without App.Run = true")
	}
	if err := notifier.Notify(context.Background(), syntheticNotification()); !errors.Is(err, errNotificationsUnavailable) {
		t.Fatalf("Notify without App.Run = %v", err)
	}
	notifier.ClearAll()
	notifier.close()
}

func TestDesktopNotifierShowsAndClearsOnceReady(t *testing.T) {
	t.Parallel()
	backend := &fakeNotificationBackend{supported: true}
	opened := 0
	notifier := newDesktopNotifierWith(backend, func() { opened++ })
	notifier.markReady()

	if !notifier.Supported() {
		t.Fatal("Supported() after ready = false")
	}
	want := syntheticNotification()
	if err := notifier.Notify(context.Background(), want); err != nil {
		t.Fatalf("Notify error = %v", err)
	}
	if len(backend.shown) != 1 || backend.shown[0] != want {
		t.Fatalf("shown = %+v, want %+v", backend.shown, want)
	}
	backend.onClick[0]()
	if opened != 1 {
		t.Fatalf("click opened Mail %d times, want 1", opened)
	}
	notifier.ClearAll()
	if backend.cleared != 1 {
		t.Fatalf("cleared = %d, want 1", backend.cleared)
	}

	backend.supported = false
	if notifier.Supported() {
		t.Fatal("Supported() ignored an unsupported desktop")
	}
}

func TestDesktopNotifierReportsDeliveryFailure(t *testing.T) {
	t.Parallel()
	backend := &fakeNotificationBackend{supported: true, showErr: errors.New("bus gone")}
	notifier := newDesktopNotifierWith(backend, func() {})
	notifier.markReady()
	if err := notifier.Notify(context.Background(), syntheticNotification()); err == nil {
		t.Fatal("Notify swallowed the backend error")
	}
}

func TestDesktopNotifierAfterCloseIsInert(t *testing.T) {
	t.Parallel()
	backend := &fakeNotificationBackend{supported: true}
	notifier := newDesktopNotifierWith(backend, func() {})
	notifier.markReady()
	notifier.close()
	if notifier.Supported() {
		t.Fatal("Supported() after close = true")
	}
	if err := notifier.Notify(context.Background(), syntheticNotification()); !errors.Is(err, errNotificationsUnavailable) {
		t.Fatalf("Notify after close = %v", err)
	}
	notifier.ClearAll()
	if backend.calls() != 0 {
		t.Fatal("the backend was used after the app quit")
	}
	notifier.markReady()
	if notifier.Supported() {
		t.Fatal("a closed notifier became ready again")
	}
}
