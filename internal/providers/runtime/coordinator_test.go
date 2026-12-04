package runtime_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	appaccount "einfach-mail/internal/application/account"
	"einfach-mail/internal/providers/runtime"
)

func TestCoordinator_RunAndCooperativeCancel(t *testing.T) {
	t.Parallel()

	coord := runtime.NewCoordinator()
	started := make(chan struct{})
	cancelled := make(chan error, 1)

	var wg sync.WaitGroup
	wg.Go(func() {
		_, err := runtime.Run(context.Background(), coord, func(opCtx context.Context) (int, error) {
			close(started)
			<-opCtx.Done()
			cancelled <- context.Cause(opCtx)
			return 0, opCtx.Err()
		})
		if !errors.Is(err, context.Canceled) {
			t.Errorf("Run err = %v, want context.Canceled", err)
		}
	})

	<-started
	if coord.ActiveCount() != 1 {
		t.Fatalf("ActiveCount = %d, want 1", coord.ActiveCount())
	}
	coord.Cancel()
	if err := coord.Wait(context.Background()); err != nil {
		t.Fatalf("Wait err = %v", err)
	}
	wg.Wait()

	if cause := <-cancelled; !errors.Is(cause, context.Canceled) {
		t.Fatalf("cause = %v, want context.Canceled", cause)
	}
	if coord.ActiveCount() != 0 {
		t.Fatalf("ActiveCount after Wait = %d, want 0", coord.ActiveCount())
	}

	// Coordinator remains usable after Cancel (unlike Close).
	val, err := runtime.Run(context.Background(), coord, func(opCtx context.Context) (string, error) {
		if opCtx.Err() != nil {
			return "", opCtx.Err()
		}
		return "ok", nil
	})
	if err != nil || val != "ok" {
		t.Fatalf("Run after Cancel = (%q, %v), want (\"ok\", nil)", val, err)
	}
}

func TestCoordinator_CallerContextCancellation(t *testing.T) {
	t.Parallel()

	var coord runtime.Coordinator // verify zero value works
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	var ran atomic.Bool
	_, err := runtime.Run(ctx, &coord, func(context.Context) (int, error) {
		ran.Store(true)
		return 1, nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Run with pre-cancelled ctx err = %v, want context.Canceled", err)
	}
	if ran.Load() {
		t.Fatal("operation ran despite pre-cancelled caller context")
	}

	ctx2, cancel2 := context.WithCancel(context.Background())
	started := make(chan struct{})
	errCh := make(chan error, 1)
	go func() {
		_, runErr := runtime.Run(ctx2, &coord, func(opCtx context.Context) (int, error) {
			close(started)
			<-opCtx.Done()
			return 0, opCtx.Err()
		})
		errCh <- runErr
	}()

	<-started
	cancel2()
	if err := <-errCh; !errors.Is(err, context.Canceled) {
		t.Fatalf("Run after caller cancel err = %v, want context.Canceled", err)
	}
}

func TestCoordinator_CloseAndShutdown(t *testing.T) {
	t.Parallel()

	t.Run("Close cancels active operations, waits, and rejects new ones", func(t *testing.T) {
		t.Parallel()

		coord := runtime.NewCoordinator()
		started := make(chan struct{})
		exited := make(chan struct{})

		var wg sync.WaitGroup
		wg.Go(func() {
			_, _ = runtime.Run(context.Background(), coord, func(opCtx context.Context) (struct{}, error) {
				close(started)
				<-opCtx.Done()
				close(exited)
				return struct{}{}, opCtx.Err()
			})
		})

		<-started
		if err := coord.Close(); err != nil {
			t.Fatalf("Close err = %v", err)
		}
		select {
		case <-exited:
		default:
			t.Fatal("Close returned before active operation exited")
		}
		if !coord.IsClosed() {
			t.Fatal("IsClosed() = false after Close()")
		}
		wg.Wait()

		_, err := runtime.Run(context.Background(), coord, func(context.Context) (int, error) {
			return 1, nil
		})
		if !errors.Is(err, runtime.ErrClosed) {
			t.Fatalf("Run after Close err = %v, want ErrClosed", err)
		}
	})

	t.Run("Shutdown respects bounded context when an operation stalls", func(t *testing.T) {
		t.Parallel()

		coord := runtime.NewCoordinator()
		started := make(chan struct{})
		release := make(chan struct{})
		done := make(chan error, 1)

		go func() {
			_, runErr := runtime.Run(context.Background(), coord, func(context.Context) (struct{}, error) {
				close(started)
				<-release
				return struct{}{}, nil
			})
			done <- runErr
		}()

		<-started
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		defer cancel()

		err := coord.Shutdown(shutdownCtx)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Shutdown err = %v, want DeadlineExceeded", err)
		}

		close(release)
		if err := <-done; err != nil {
			t.Fatalf("stalled operation err = %v, want nil", err)
		}
		if err := coord.Wait(context.Background()); err != nil {
			t.Fatalf("Wait after release err = %v", err)
		}
	})
}

func TestRunWithAccountCancellation_PreAndPostCommit(t *testing.T) {
	t.Parallel()

	t.Run("cancelling before BeginCredentialCommit aborts operation with ErrSignInCancelled", func(t *testing.T) {
		t.Parallel()

		coord := runtime.NewCoordinator()
		cancellation := appaccount.NewOperationCancellation()
		started := make(chan struct{})
		errCh := make(chan error, 1)

		go func() {
			_, err := runtime.RunWithAccountCancellation(
				context.Background(),
				coord,
				cancellation,
				func(opCtx context.Context) (string, error) {
					close(started)
					<-opCtx.Done()
					return "", opCtx.Err()
				},
			)
			errCh <- err
		}()

		<-started
		cancellation.Cancel()
		if err := <-errCh; !errors.Is(err, appaccount.ErrSignInCancelled) {
			t.Fatalf("err = %v, want ErrSignInCancelled", err)
		}
	})

	t.Run("cancelling caller context after BeginCredentialCommit lets commit finish", func(t *testing.T) {
		t.Parallel()

		coord := runtime.NewCoordinator()
		cancellation := appaccount.NewOperationCancellation()
		callerCtx, callerCancel := context.WithCancel(context.Background())

		commitStarted := make(chan struct{})
		releaseCommit := make(chan struct{})
		resCh := make(chan string, 1)
		errCh := make(chan error, 1)

		go func() {
			res, err := runtime.RunWithAccountCancellation(
				callerCtx,
				coord,
				cancellation,
				func(opCtx context.Context) (string, error) {
					if err := cancellation.BeginCredentialCommit(); err != nil {
						return "", err
					}
					close(commitStarted)
					<-releaseCommit
					if opCtx.Err() != nil {
						return "", opCtx.Err()
					}
					return "committed", nil
				},
			)
			resCh <- res
			errCh <- err
		}()

		<-commitStarted
		callerCancel()
		cancellation.Cancel()
		close(releaseCommit)

		if err := <-errCh; err != nil {
			t.Fatalf("err = %v, want nil after commit started", err)
		}
		if res := <-resCh; res != "committed" {
			t.Fatalf("res = %q, want \"committed\"", res)
		}
	})

	t.Run("pre-cancelled caller context cancels before operation starts", func(t *testing.T) {
		t.Parallel()

		coord := runtime.NewCoordinator()
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		var ran atomic.Bool
		_, err := runtime.RunWithAccountCancellation(
			ctx,
			coord,
			appaccount.NewOperationCancellation(),
			func(context.Context) (string, error) {
				ran.Store(true)
				return "ok", nil
			},
		)
		if !errors.Is(err, appaccount.ErrSignInCancelled) {
			t.Fatalf("err = %v, want ErrSignInCancelled", err)
		}
		if ran.Load() {
			t.Fatal("operation ran despite cancelled caller context")
		}
	})
}
