package faults

// Category classifies a failure by how a caller can retry it. Its zero value is Unknown.
type Category int

const (
	// Unknown is a failure no store module classified. It isn't transient.
	Unknown Category = iota
	// Contention is a lost race with another transaction or lock holder: retry straight away, with jitter. The unit to
	// retry is the whole transaction, not the failed statement, since the server may already have rolled it back.
	Contention
	// Capacity is a server out of connections, memory or another resource: retry after backing off.
	Capacity
	// Unavailable is a server shutting down, starting, failing over or read-only: reconnect and wait longer.
	Unavailable
	// Timeout is a statement the server cut off: whether to retry is the caller's call.
	Timeout
	// Constraint is a call that conflicts with the data already stored: never retry.
	Constraint
	// Input is a call whose own values or shape are invalid: never retry.
	Input
	// Missing is a call addressing something that doesn't exist, such as a key, table, queue or script: never retry.
	Missing
	// Denied is a failed authentication or authorisation: never retry.
	Denied
)

// String returns the category's lower-case name, such as contention, and unknown for a value outside the set.
func (c Category) String() string {
	switch c {
	case Contention:
		return "contention"
	case Capacity:
		return "capacity"
	case Unavailable:
		return "unavailable"
	case Timeout:
		return "timeout"
	case Constraint:
		return "constraint"
	case Input:
		return "input"
	case Missing:
		return "missing"
	case Denied:
		return "denied"
	case Unknown:
		return "unknown"
	default:
		return "unknown"
	}
}

// Transient reports whether the same call may succeed later: true for Contention, Capacity, Unavailable and Timeout.
// It's a default, not a policy; the sentinel and the code are there to override it.
func (c Category) Transient() bool {
	switch c {
	case Contention, Capacity, Unavailable, Timeout:
		return true
	case Unknown, Constraint, Input, Missing, Denied:
		return false
	default:
		return false
	}
}
