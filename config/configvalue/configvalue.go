// Package configvalue provides config field types whose value the operator gives either in the config itself or in a
// file, and a Reloader that keeps file-backed values current as their files change.
//
// A Value takes a literal or an RFC 8089 file URI, such as file:///run/secrets/db, and is what a new setting should be;
// a File always takes a path, for exceptional cases such as an existing *_file key a module must keep. Both decode from
// text, so a config loader sets them from a config file or the environment like any other key, and loading reads no
// file. The module that uses a value opens it, which reads its file and returns a Reloader. Reading the Reloader
// re-reads the file at most once per interval, swapping in changed contents and keeping the last good value when a
// refresh fails, with nothing to start or stop.
package configvalue
