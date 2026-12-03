package applicationtest

import (
	"slices"
	"sync"
)

// CallLog records port calls in order. It is safe for concurrent use.
type CallLog struct {
	mu    sync.Mutex
	calls []string
}

// Record appends a call named name.
func (l *CallLog) Record(name string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.calls = append(l.calls, name)
}

// Calls returns the recorded calls in order.
func (l *CallLog) Calls() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.calls)
}

// Count returns how often name was called.
func (l *CallLog) Count(name string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	count := 0
	for _, call := range l.calls {
		if call == name {
			count++
		}
	}
	return count
}
