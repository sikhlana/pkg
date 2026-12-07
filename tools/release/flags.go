package main

import (
	"fmt"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"go.saifmahmud.name/pkg/tools/release/gorelease"
	"go.saifmahmud.name/pkg/tools/release/vulncheck"
)

// jobsFlag adds --jobs to cmd, defaulting to GOMAXPROCS, and returns where its value lands. A value below 1 fails as
// the flag is parsed, before cmd does any work.
func jobsFlag(cmd *cobra.Command, usage string) *int {
	n := runtime.GOMAXPROCS(0)
	cmd.Flags().Var(jobsValue{n: &n}, "jobs", usage)

	return &n
}

// jobsValue is --jobs: a count of at least 1, checked when it's set.
type jobsValue struct {
	n *int
}

func (v jobsValue) Set(s string) error {
	n, err := strconv.Atoi(s)

	switch {
	case err != nil:
		return fmt.Errorf("%w, not %q", errJobs, s)
	case n < 1:
		return fmt.Errorf("%w, not %d", errJobs, n)
	}

	*v.n = n

	return nil
}

func (v jobsValue) String() string {
	return strconv.Itoa(*v.n)
}

func (jobsValue) Type() string {
	return "int"
}

// goreleaseMemoryFlag adds --gorelease-memory-mib to cmd, defaulting to gorelease.DefaultMemoryLimit, and returns where
// its value lands, in MiB. A value below 1 fails as the flag is parsed, before cmd does any work.
func goreleaseMemoryFlag(cmd *cobra.Command, usage string) *int {
	mib := gorelease.DefaultMemoryLimit >> 20
	cmd.Flags().Var(goreleaseMemoryValue{mib: &mib}, "gorelease-memory-mib", usage)

	return &mib
}

// goreleaseMemoryValue is --gorelease-memory-mib: a cap of at least 1 MiB, checked when it's set.
type goreleaseMemoryValue struct {
	mib *int
}

func (v goreleaseMemoryValue) Set(s string) error {
	mib, err := strconv.Atoi(s)

	switch {
	case err != nil:
		return fmt.Errorf("%w, not %q", errGoreleaseMemory, s)
	case mib < 1:
		return fmt.Errorf("%w, not %d", errGoreleaseMemory, mib)
	}

	*v.mib = mib

	return nil
}

func (v goreleaseMemoryValue) String() string {
	return strconv.Itoa(*v.mib)
}

func (goreleaseMemoryValue) Type() string {
	return "int"
}

// binaryFlag adds the repeatable --binary name=path to cmd and returns where its values land. A malformed or repeated
// name fails as the flag is parsed.
func binaryFlag(cmd *cobra.Command, usage string) *[]vulncheck.Binary {
	var binaries []vulncheck.Binary
	cmd.Flags().Var(binariesValue{binaries: &binaries}, "binary", usage)

	return &binaries
}

// binariesValue is --binary: name=path pairs, each name once.
type binariesValue struct {
	binaries *[]vulncheck.Binary
}

func (v binariesValue) Set(s string) error {
	name, path, ok := strings.Cut(s, "=")

	if !ok || name == "" || path == "" ||
		slices.ContainsFunc(*v.binaries, func(b vulncheck.Binary) bool { return b.Name == name }) {
		return fmt.Errorf("%w, not %q", errBinary, s)
	}

	*v.binaries = append(*v.binaries, vulncheck.Binary{Name: name, Path: path})

	return nil
}

func (v binariesValue) String() string {
	pairs := make([]string, 0, len(*v.binaries))

	for _, b := range *v.binaries {
		pairs = append(pairs, b.Name+"="+b.Path)
	}

	return strings.Join(pairs, ",")
}

func (binariesValue) Type() string {
	return "name=path"
}
