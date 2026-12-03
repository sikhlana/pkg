// Package configvalue provides config field types whose value the operator gives either in the config itself or in a
// file, and a Reloader that keeps file-backed values current as their files change.
//
// A Value takes a literal or an RFC 8089 file URI, such as file:///run/secrets/db; a File always takes a path, for
// existing *_file keys. Decoding reads no file. Opening returns a Reloader that re-reads at most once per interval and
// keeps the last good value, with nothing to start or stop.
package configvalue
