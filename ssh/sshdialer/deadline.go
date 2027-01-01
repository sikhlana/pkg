package sshdialer

import (
	"sync"
	"time"
)

// deadline is one of a connection's two deadlines, as a channel that's closed once it has passed.
type deadline struct {
	mu    sync.Mutex
	timer *time.Timer
	over  chan struct{}
}

func newDeadline() *deadline {
	return &deadline{over: make(chan struct{})}
}

// passed returns a channel that's closed once the deadline has passed. Moving a deadline that hasn't passed yet moves it
// for whoever waits on the channel too.
func (d *deadline) passed() <-chan struct{} {
	d.mu.Lock()
	defer d.mu.Unlock()

	return d.over
}

// set moves the deadline to at, or takes it away when at is zero.
func (d *deadline) set(at time.Time) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if d.timer != nil && !d.timer.Stop() {
		<-d.over // the timer has gone off, and its func may not have run yet
	}

	d.timer = nil

	select {
	case <-d.over:
		d.over = make(chan struct{})
	default:
	}

	if at.IsZero() {
		return
	}

	over := d.over
	left := time.Until(at)

	if left <= 0 {
		close(over)

		return
	}

	d.timer = time.AfterFunc(left, func() { close(over) })
}
