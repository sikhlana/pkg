package filesystemtest

import "go.saifmahmud.name/pkg/filesystem"

// MostBytes is more than the suite ever reads of one open file.
const MostBytes = mostBytes

// Watched returns driver as the suite has it, and what has the suite give up on it.
func Watched(driver filesystem.Driver) (filesystem.Driver, func()) {
	w := newWatch()

	return &watched{Driver: driver, w: w}, w.giveUp
}

// Target is what the suite has io's functions write to.
type Target = target

// UseWritings calls use with each way the suite has of writing contents to a target with one of io's functions, and its
// name.
func UseWritings(contents string, use func(name string, write func(to Target) error)) {
	for _, w := range writings(contents) {
		use(w.name, func(to Target) error { return second(w.use(to)) })
	}
}
