// Package fxwiring is how this repo's modules wire themselves into fx: one name rule for instance and declared names,
// the per-instance tags, named instances built from their spec, singletons with optional settings, registered factories
// that build what an instance runs on from its config section, and the check that operator config names only what code
// declared. Modules use it; their consumers never import it.
//
// A module keeps one [Wiring] in a package-level variable, built by [For] from its [fx.Module] name, and calls its
// methods, so every tag and error carries the module's name without repeating it.
package fxwiring

import (
	"fmt"
	"strings"

	"go.uber.org/fx"
)

// Wiring wires one module into fx. Every tag it builds and every error it returns names the module. The zero Wiring
// isn't usable; build one with [For].
type Wiring struct {
	module string
}

// For returns the [Wiring] of the module whose [fx.Module] name is module: lowercase ASCII letters and digits, in
// segments joined by "/" for a package below a module's root ("telemetry/trace"). It panics on any other name, since
// module names are constants and a bad one is a programming error.
func For(module string) Wiring {
	if !validModule(module) {
		panic(fmt.Sprintf("fxwiring: For: invalid module name %q", module))
	}

	return Wiring{module: module}
}

// Module returns an [fx.Module] under the module's name holding opts, for a module whose Module isn't built by
// [Wiring.Singleton].
func (w Wiring) Module(opts ...fx.Option) fx.Option {
	return fx.Module(w.module, opts...)
}

// CheckName returns an error matching [ErrInvalidName], naming the module and name, unless name is non-empty and holds
// only lowercase ASCII letters, digits, "-" and "_". It's the check every name fxwiring takes goes through, for a
// module that's given a name at runtime.
func (w Wiring) CheckName(name string) error {
	if !validName(name) {
		return fmt.Errorf("%w: %s: %q", ErrInvalidName, w.module, name)
	}

	return nil
}

// NameTag returns the name tag name:"<module>:<purpose>:<name>", which a module provides one instance's purpose under,
// such as redisclient's client named cache.
func (w Wiring) NameTag(purpose, name string) string {
	return fmt.Sprintf(`name:"%s:%s:%s"`, w.module, purpose, name)
}

// InstanceGroupTag returns the group tag group:"<module>:<purpose>:<name>" of a group keyed by an instance name, such
// as httpserver's middleware of the server named api.
func (w Wiring) InstanceGroupTag(purpose, name string) string {
	return fmt.Sprintf(`group:"%s:%s:%s"`, w.module, purpose, name)
}

// checkKind panics, naming fn, unless kind follows the name rule: kinds are constants, so a bad one is a programming
// error.
func checkKind(fn, kind string) {
	if !validName(kind) {
		panic(fmt.Sprintf("fxwiring: %s: invalid kind %q", fn, kind))
	}
}

// validModule reports whether module is lowercase ASCII letters and digits, in non-empty segments joined by "/".
func validModule(module string) bool {
	for segment := range strings.SplitSeq(module, "/") {
		if segment == "" || strings.ContainsFunc(segment, func(r rune) bool { return !isLower(r) && !isDigit(r) }) {
			return false
		}
	}

	return true
}

// validName reports whether name is non-empty and holds only lowercase ASCII letters, digits, "-" and "_".
func validName(name string) bool {
	return name != "" && !strings.ContainsFunc(name, func(r rune) bool {
		return !isLower(r) && !isDigit(r) && r != '-' && r != '_'
	})
}

func isLower(r rune) bool { return r >= 'a' && r <= 'z' }

func isDigit(r rune) bool { return r >= '0' && r <= '9' }
