// Package other holds a struct named Settings that belongs to no module under test, for the tests that check fxwiring
// refuses another module's Settings.
package other

// Settings is another package's Settings.
type Settings struct{ Level int }
