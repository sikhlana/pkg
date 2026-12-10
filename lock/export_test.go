package lock

import "time"

// Leases returns how many leases l keeps, expired ones included.
func (l *Local) Leases() int {
	l.mu.Lock()
	defer l.mu.Unlock()

	return len(l.leases)
}

// Jittered returns d varied as the wait's backoff varies it.
func Jittered(d time.Duration) time.Duration {
	return jittered(d)
}

// Block takes l's lock, so its calls wait, until the returned function gives it back.
func (l *Local) Block() func() {
	l.mu.Lock()

	return l.mu.Unlock
}
