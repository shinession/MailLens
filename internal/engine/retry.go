package engine

import "sync"

const (
	// recipientSkipRuns is how many runs a message whose recipients could not be read stays out of the pass.
	recipientSkipRuns = 3
	// retryMemoryMax bounds what a RetryMemory holds. Beyond it new failures are not remembered, which only means that
	// those messages are tried again in the next run.
	retryMemoryMax = 20000
)

// RetryMemory is what a program that runs the engine again and again keeps between the runs, so that a few messages
// that cannot be read do not stand in the way of all the others.
//
// The recipients pass goes through the messages newest first and stops when ten in a row cannot be read, because
// Outlook is then most likely not answering. Messages that fail for good would be first in the queue of every run, stop
// every run and the older mail would never be reached. A message that failed waits out the next few runs and is then
// tried again, so a pass that stopped early carries on behind them in the following run. The memory lives as long as
// the process: a restart tries everything again. A nil *RetryMemory remembers nothing.
type RetryMemory struct {
	mu    sync.Mutex
	run   int
	until map[int64]int // message id -> the first run in which it is tried again
}

// NewRetryMemory returns an empty memory.
func NewRetryMemory() *RetryMemory { return &RetryMemory{until: map[int64]int{}} }

// nextRun counts a run and lets the messages whose time has come be tried again.
func (m *RetryMemory) nextRun() {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.run++
	for id, first := range m.until {
		if first <= m.run {
			delete(m.until, id)
		}
	}
}

// waiting reports whether a message failed a few runs ago and has to wait.
func (m *RetryMemory) waiting(id int64) bool {
	if m == nil {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	first, ok := m.until[id]
	return ok && m.run < first
}

// failed remembers that a message could not be read in this run.
func (m *RetryMemory) failed(id int64) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, known := m.until[id]; !known && len(m.until) >= retryMemoryMax {
		return
	}
	m.until[id] = m.run + recipientSkipRuns + 1
}

// forget drops a message that was read after all.
func (m *RetryMemory) forget(id int64) {
	if m == nil {
		return
	}
	m.mu.Lock()
	delete(m.until, id)
	m.mu.Unlock()
}
