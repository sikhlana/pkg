package sshfilesystem

import (
	"io"
	"slices"
	"strings"
	"time"
)

const (
	// chunk is how much one request to read asks for, as pkg/sftp sends it, and how much one to write sends.
	chunk = 32 << 10

	// mostAhead is the most an open file asks for at once, and holds for both ways of reading together, in bytes.
	mostAhead = 1 << 20
)

// ahead reads a file in order, asking the server for twice as much each time it needs more, so that a long round trip
// doesn't set the speed. When that takes long it's the link that does, and it asks for half as much. What it holds is good
// until the file is written through the same handle. It belongs to whoever holds the lock beside it.
type ahead struct {
	// next is the offset after what was last given out, once begun.
	next  int64
	begun bool

	// changes is how often the file had been changed when what's held was asked for.
	changes int64

	// held is what's been read past next, in buffer, and err what the server ended it with.
	held   []byte
	err    error
	buffer []byte

	// asked is how much was last asked for, and took how long that was in coming.
	asked int
	took  time.Duration
}

// goesOn reports whether a read at off goes on from the last one, with nothing changed since.
func (a *ahead) goesOn(f *file, off int64) bool {
	return a.begun && a.next == off && a.changes == f.changes.Load()
}

// startAt drops what's held, and has the next read at off go on from here. changes is how often the file had been changed
// by the time what comes before off was asked for.
func (a *ahead) startAt(f *file, off, changes int64) {
	a.drop(f)
	a.next, a.begun, a.changes = off, true, changes
}

// drop drops what's held, and starts small again.
func (a *ahead) drop(f *file) {
	f.holds.Add(-int64(cap(a.buffer)))
	*a = ahead{}
}

// moveTo has the next read be at off. Moving forward within what's held, as a reader of an archive does past each entry,
// keeps the rest of it.
func (a *ahead) moveTo(f *file, off int64) {
	skipped := off - a.next

	if skipped < 0 || skipped > int64(len(a.held)) {
		a.drop(f)

		return
	}

	a.held = a.held[skipped:]
	a.next = off
	a.letGo(f)
}

// letGo lets go of the buffer once all of it has been given out and nothing comes after it.
func (a *ahead) letGo(f *file) {
	if len(a.held) == 0 && a.err != nil {
		f.holds.Add(-int64(cap(a.buffer)))
		a.held, a.buffer = nil, nil
	}
}

// read reads some of the file at off to b, which isn't empty. It returns an error only with no bytes.
func (a *ahead) read(f *file, b []byte, off int64) (int, error) {
	if !a.goesOn(f, off) {
		a.startAt(f, off, f.changes.Load())
	}

	if len(a.held) > 0 {
		return a.give(f, b), nil
	}

	if err := a.err; err != nil {
		a.startAt(f, off, a.changes) // Nothing is held at the end.

		return 0, err
	}

	if a.took < f.conn.link.settings.quick() {
		a.asked = min(max(2*a.asked, chunk), mostAhead)
	} else {
		a.asked = max(a.asked/2, chunk)
	}

	if len(b) < a.asked {
		a.makeRoom(f, a.asked)
	}

	// Whoever asks for as much gets it straight from the server.
	if len(b) >= len(a.buffer) || len(b) >= a.asked {
		n, err := a.fetch(f, b, off)

		if n == 0 {
			a.startAt(f, off, a.changes)

			return 0, err
		}

		a.next += int64(n)
		a.err = err
		a.letGo(f)

		return n, nil
	}

	n, err := a.fetch(f, a.buffer, off)
	a.held, a.err = a.buffer[:n], err

	if n == 0 {
		a.startAt(f, off, a.changes)

		return 0, err
	}

	return a.give(f, b), nil
}

// fetch is the file's, and notes how long it took.
func (a *ahead) fetch(f *file, b []byte, off int64) (int, error) {
	began := time.Now()
	n, err := f.fetch(b, off)
	a.took = time.Since(began)

	return n, err
}

// give gives out some of what's held.
func (a *ahead) give(f *file, b []byte) int {
	n := copy(b, a.held)
	a.held = a.held[n:]
	a.next += int64(n)
	a.letGo(f)

	return n
}

// readAt fills b from off, reading ahead only when it goes on from where the last one ended. One that jumps about costs
// what it asks for.
func (a *ahead) readAt(f *file, b []byte, off int64) (int, error) {
	if !a.goesOn(f, off) {
		changes := f.changes.Load()
		n, err := f.fetch(b, off)
		a.startAt(f, off+int64(n), changes)

		return n, err
	}

	read := 0

	for read < len(b) {
		n, err := a.read(f, b[read:], off+int64(read))
		read += n

		if err != nil {
			return read, err
		}
	}

	return read, nil
}

// makeRoom has the buffer be size bytes, or as many as there's room for beside the other way of reading. It never takes the
// last chunk, which the other can have whenever it starts.
func (a *ahead) makeRoom(f *file, size int) {
	own := cap(a.buffer)
	size = min(size, mostAhead-chunk)

	if int(f.holds.Load())-own+size > mostAhead {
		f.clearBeside(a)
	}

	for {
		holds := int(f.holds.Load())
		size = min(size, mostAhead-(holds-own))

		if size <= own {
			a.buffer = a.buffer[:size]

			return
		}

		if f.holds.CompareAndSwap(int64(holds), int64(holds-own+size)) {
			a.held, a.buffer = nil, nil // What's held is empty, and would still keep the old one.
			a.buffer = make([]byte, size)

			return
		}
	}
}

// clearBeside has the other way of reading than a hold no more than half of what the file may, unless a read is at it.
// Whoever reads holds the lock of its own, so this never waits for the other's.
func (f *file) clearBeside(a *ahead) {
	other, using := &f.inOrder, &f.mu

	if a == other {
		other, using = &f.byOffset, &f.offsets
	}

	if using.TryLock() {
		defer using.Unlock()

		other.shrink(f)
	}
}

// shrink has it hold no more than half of what the file may, and what's next of what was read ahead. The rest is asked for
// again.
func (a *ahead) shrink(f *file) {
	if cap(a.buffer) <= mostAhead/2 {
		return
	}

	kept := a.held[:min(len(a.held), mostAhead/2)]

	if len(kept) < len(a.held) {
		a.err = nil // It came after what's left out.
	}

	f.holds.Add(int64(len(kept) - cap(a.buffer)))
	a.buffer = make([]byte, len(kept))
	a.held = a.buffer[:copy(a.buffer, kept)]
}

// fetch fills b from off, and returns an error when it can't, io.EOF as itself. What's more than a chunk is asked for at
// once. pkg/sftp then takes a short answer for the end, and one that says OK and has no data for a whole part, so what those
// leave is asked for again, a chunk at a time: that returns what the server has until it says that it's at the end, fails or
// has nothing to say.
func (f *file) fetch(b []byte, off int64) (int, error) {
	read := 0

	if len(b) > chunk {
		markUnread(b)

		n, err := f.remote.ReadAt(b, off)
		read = firstUnread(b[:n])

		if read == n && (n == 0 || err != io.EOF) { //nolint:errorlint // See readError.
			return n, f.readError(err)
		}
	}

	for read < len(b) {
		part := b[read:min(read+chunk, len(b))]
		n, err := f.remote.ReadAt(part, off+int64(read))
		read += n

		if err == nil && n < len(part) {
			return read, failed("read", f.name, emptyAnswerError("data"))
		}

		if err != nil {
			return read, f.readError(err)
		}
	}

	return read, nil
}

// readError returns err, what pkg/sftp returned for a read, io.EOF as itself: it's bare for the end, and wrapped for a loss.
func (f *file) readError(err error) error {
	if err == io.EOF { //nolint:errorlint // See above.
		return err
	}

	return f.conn.explain("read", f.name, err)
}

// unread is what each chunk of a buffer starts with until it has been read.
const unread = "\xd1\x8b\x0f\xe6\x5a\x93\x2c\x77"

// markUnread marks each chunk of b.
func markUnread(b []byte) {
	for part := range slices.Chunk(b, chunk) {
		copy(part, unread)
	}
}

// firstUnread returns where the first chunk of b starts that still has its mark, or the length of b. A file can have the same
// there, which costs another request and nothing more.
func firstUnread(b []byte) int {
	at := 0

	for part := range slices.Chunk(b, chunk) {
		if strings.HasPrefix(unread, string(part[:min(len(part), len(unread))])) {
			return at
		}

		at += len(part)
	}

	return at
}
