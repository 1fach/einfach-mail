package mail_test

import (
	"errors"
	"testing"
	"time"

	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

func TestRestoreSyncStateReplacementScanMayAwaitItsInitialQuery(t *testing.T) {
	t.Parallel()
	cutoff := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	link := domainshared.Some(domainmail.NewDeltaLink("https://example.test/delta"))
	generation := domainshared.Some(uint64(1))

	awaiting, err := appmail.RestoreSyncState(appmail.SyncCheckpoint{Cutoff: cutoff, FullSyncGeneration: generation})
	if err != nil {
		t.Fatalf("a replacement with no link yet = %v, want it restored", err)
	}
	if !awaiting.IsRebuilding() || awaiting.Request().IsSome() || awaiting.IsSynchronized() {
		t.Errorf("state = %v, want a rebuilding folder whose next request is the initial query", awaiting)
	}

	for name, checkpoint := range map[string]appmail.SyncCheckpoint{
		"generation zero":                 {Cutoff: cutoff, FullSyncGeneration: domainshared.Some(uint64(0)), NextLink: link},
		"completed link and no next link": {Cutoff: cutoff, FullSyncGeneration: generation, DeltaLink: link},
	} {
		if _, err := appmail.RestoreSyncState(checkpoint); !errors.Is(err, appshared.ErrCacheInvalidData) {
			t.Errorf("%s: err = %v, want ErrCacheInvalidData", name, err)
		}
	}
}
