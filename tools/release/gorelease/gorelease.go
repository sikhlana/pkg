// Package gorelease builds and runs gorelease, which compares a module's exported API with a released version and
// suggests the next version.
package gorelease

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Package is the gorelease command the tool's go.mod pins.
const Package = "golang.org/x/exp/cmd/gorelease"

// BaseNone compares against nothing, for a module with no release yet.
const BaseNone = "none"

// DefaultTimeout bounds one gorelease run, including fetching the base version, so a stalled download can't hold CI for
// hours.
const DefaultTimeout = 10 * time.Minute

// timeoutCause explains a run stopped by the timeout.
const timeoutCause = "a stalled download of the base version, or x/exp/apidiff recursing slowly on a cycle of generic " +
	"methods"

var suggestedVersion = regexp.MustCompile(`(?m)^Suggested version: (v\S+)`)

// Runner runs a gorelease binary.
type Runner struct {
	// Path is the gorelease executable.
	Path string
	// Timeout bounds one run. Zero means DefaultTimeout.
	Timeout time.Duration
	// MemoryLimit caps one run's resident memory, in bytes. Zero means DefaultMemoryLimit.
	MemoryLimit uint64
}

// Result is gorelease's verdict on one module.
type Result struct {
	// Output is gorelease's combined standard output and error.
	Output string
	// Suggested is the lowest version gorelease allows, such as v0.4.0, or empty when it suggests none.
	Suggested string
	// Failed reports a non-zero exit status.
	Failed bool
	// Incompatible reports that gorelease found incompatible API changes it can't suggest a version for, as for a
	// module past v1.
	Incompatible bool
}

// Build compiles the gorelease version pinned by toolDir's go.mod into outDir, with GOWORK=off.
func Build(ctx context.Context, toolDir, outDir string) (Runner, error) {
	bin := filepath.Join(outDir, "gorelease")

	var output bytes.Buffer

	cmd := exec.CommandContext(ctx, "go", "build", "-o", bin, Package)
	cmd.Dir = toolDir

	cmd.Env = append(cmd.Environ(), "GOWORK=off")
	cmd.Stdout = &output
	cmd.Stderr = &output

	if err := cmd.Run(); err != nil {
		return Runner{}, fmt.Errorf("building gorelease: %w: %s", err, strings.TrimSpace(output.String()))
	}

	return Runner{Path: bin}, nil
}

// Run compares the module in dir against base, a version such as v0.3.0 or BaseNone, with GOWORK=off so sibling modules
// resolve as a consumer sees them. gorelease exiting non-zero sets Result.Failed rather than returning an error.
//
// Run stops gorelease once it runs past r.Timeout, returning an error wrapping ErrTimeout, or once its resident memory,
// read every 100 ms, passes r.MemoryLimit, returning one wrapping ErrMemoryLimit. Either error names the bound, base
// and known causes, not dir or gorelease's output; the returned Result carries the output so far. A cancelled ctx
// returns ctx's cause. Any other error means gorelease couldn't run at all.
func (r Runner) Run(ctx context.Context, dir, base string) (Result, error) {
	timeout := r.Timeout

	if timeout == 0 {
		timeout = DefaultTimeout
	}

	limit := r.MemoryLimit

	if limit == 0 {
		limit = DefaultMemoryLimit
	}

	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)

	ctx, cancel := context.WithTimeoutCause(ctx, timeout, ErrTimeout)
	defer cancel()

	var output bytes.Buffer

	cmd := exec.CommandContext(ctx, r.Path, "-base="+base) //nolint:gosec // The tool's own gorelease, not user input.
	cmd.Dir = dir

	cmd.Env = append(cmd.Environ(), "GOWORK=off")
	cmd.Stdout = &output
	cmd.Stderr = &output
	// gorelease starts go commands of its own; don't wait on their pipes after it's killed.
	cmd.WaitDelay = 10 * time.Second

	if err := cmd.Start(); err != nil {
		return Result{}, fmt.Errorf("running gorelease in %s: %w", dir, err)
	}

	watchCtx, endWatch := context.WithCancel(ctx)
	watched := make(chan struct{})

	go func() {
		defer close(watched)

		watchMemory(watchCtx, stop, cmd.Process.Pid, limit)
	}()

	err := cmd.Wait()

	endWatch()
	<-watched

	out := strings.TrimSpace(output.String())

	switch cause := context.Cause(ctx); {
	case errors.Is(cause, ErrMemoryLimit):
		return Result{Output: out}, fmt.Errorf("%w against %s: %s", cause, base, memoryCause)
	case errors.Is(cause, ErrTimeout):
		return Result{Output: out}, fmt.Errorf("%w after %s against %s: %s", ErrTimeout, timeout, base, timeoutCause)
	case cause != nil:
		return Result{}, fmt.Errorf("running gorelease in %s: %w", dir, cause)
	}

	if _, exited := errors.AsType[*exec.ExitError](err); err != nil && !exited {
		return Result{}, fmt.Errorf("running gorelease in %s: %w", dir, err)
	}

	result := Result{
		Output:       out,
		Failed:       err != nil,
		Incompatible: strings.Contains(out, "Incompatible changes were detected."),
	}

	if match := suggestedVersion.FindStringSubmatch(result.Output); match != nil {
		result.Suggested = match[1]
	}

	return result, nil
}
