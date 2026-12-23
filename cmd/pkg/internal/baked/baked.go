// Package baked holds the values pkg bakes in from this repository when a release is made: the Go version and tool
// pins a scaffold declares, and the index of library modules pkg docs lists. internal/gen writes them; make gowork and
// make check-generated run it.
package baked

// Module is a library module of this repository, as the index lists it.
type Module struct {
	// Path is the module path.
	Path string
	// Package is the module's package name, which pkg docs takes in place of its path.
	Package string
	// Overview is its README's overview paragraph, without markup.
	Overview string
}
