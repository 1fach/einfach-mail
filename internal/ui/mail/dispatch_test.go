package mail

import (
	"slices"
	"sync"
	"testing"
	"time"

	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

// writeLog records the writes that reach the provider.
type writeLog struct {
	mu      sync.Mutex
	methods []string
}

func logWrites(h *mailTestHarness) *writeLog {
	log := &writeLog{}
	h.provider.OnWrite = func(method string) {
		log.mu.Lock()
		defer log.mu.Unlock()
		log.methods = append(log.methods, method)
	}
	return log
}

func (l *writeLog) all() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.methods)
}

// TestARepeatedMessageCommandDispatchesOnce runs the handler of a command twice
// before the window draws again, as two fast clicks do, and once more while the
// write is in flight.
func TestARepeatedMessageCommandDispatchesOnce(t *testing.T) {
	for name, id := range map[string]string{
		"archive": cmdArchive, "delete": cmdDelete, "junk": cmdJunk, "flag": cmdFlag, "mark unread": cmdReadState,
	} {
		t.Run(name, func(t *testing.T) {
			h := newPopoutHarness(t)
			h.read(t, firstRow, "r1")
			started, gate := make(chan struct{}, 4), make(chan struct{})
			log := logWrites(h.mailTestHarness)
			block := func() { started <- struct{}{}; <-gate }
			move := func(id domainshared.MessageID) (domainshared.MessageID, error) { block(); return id, nil }
			h.provider.MoveFn, h.provider.JunkFn = move, move
			h.provider.SetFlagFn = func(f domainmail.FollowUpFlagStatus) (domainmail.FollowUpFlagStatus, error) { block(); return f, nil }
			h.provider.SetReadStateFn = func(r domainmail.ReadState) (domainmail.ReadState, error) { block(); return r, nil }

			run := h.view.commandAction(id)
			run()
			run()
			<-started
			h.tt.Frame()
			run()
			close(gate)
			waitMailUntil(t, h.tt, func() bool { return !h.view.messageUpdateInProgress() }, "the write to finish")
			if got := log.all(); len(got) != 1 {
				t.Fatalf("writes = %v, want exactly one", got)
			}
		})
	}
}

func TestARepeatedSendDispatchesOnce(t *testing.T) {
	h := newPopoutHarness(t)
	cs := openInline(t, h)
	cs.to.Set("bob@example.test")
	cs.subject.Set("Synthetic plan")
	cs.body.Set("Synthetic body")
	started, gate := make(chan struct{}, 4), make(chan struct{})
	h.provider.SendFn = func() error { started <- struct{}{}; <-gate; return nil }
	log := logWrites(h.mailTestHarness)

	send := h.view.act(h.view.submitComposer)
	send()
	send()
	<-started
	// A second submission would come back refused and unlock the composer while
	// the first still runs, so give one time to.
	for range 20 {
		h.tt.Frame()
		send()
		time.Sleep(time.Millisecond)
	}
	if !cs.inFlight || cs.status != composerSending || h.view.CanNavigateAway() {
		t.Fatal("the repeated send disturbed the one in flight")
	}
	close(gate)
	waitMailUntil(t, h.tt, func() bool { return !cs.inFlight }, "the send to finish")
	h.tt.Frame()
	send()
	if got := log.all(); len(got) != 1 {
		t.Fatalf("writes = %v, want exactly one send", got)
	}
}

func TestACommandDisabledMeanwhileDoesNotRun(t *testing.T) {
	h := newPopoutHarness(t)
	h.read(t, firstRow, "r1")
	log := logWrites(h.mailTestHarness)
	archive := h.view.commandAction(cmdArchive)
	h.view.commit(func() { h.view.folderWriteSyncReq = true })
	archive()
	if h.view.messageUpdateInProgress() || len(log.all()) != 0 {
		t.Fatalf("a command that needs a sync first was dispatched: %v", log.all())
	}
}
