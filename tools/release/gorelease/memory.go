package gorelease

import (
	"context"
	"fmt"
	"time"

	"github.com/shirou/gopsutil/v4/process"
)

// DefaultMemoryLimit caps one gorelease run's resident memory, about six times an ordinary comparison's peak.
const DefaultMemoryLimit = 2 << 30

// pollInterval is how often the watchdog reads gorelease's resident memory; at the runaway's measured growth of about
// 6 GB a second, it bounds the overshoot past the limit near 0.6 GB.
const pollInterval = 100 * time.Millisecond

// memoryCause explains a run stopped by the memory limit, with what the author can do about it.
const memoryCause = "an x/exp/apidiff older than v0.0.0-20261204235906-32bfc6760be1 recurses without end on a cycle of " +
	"generic methods, such as a generic method returning its own type instantiated with the method's type parameter " +
	"(golang/go#83666); check the golang.org/x/exp that tools/release pins"

// watchMemory reads pid's resident memory every pollInterval until ctx is done, and calls stop with a cause wrapping
// ErrMemoryLimit once it passes limit bytes. A failed read is skipped and the next poll tries again; ctx ends once the
// process exits. Failing to find the process at the start, as on a platform gopsutil can't read, ends the watch
// without stopping the run.
func watchMemory(ctx context.Context, stop context.CancelCauseFunc, pid int, limit uint64) {
	proc, err := process.NewProcessWithContext(ctx, int32(pid)) //nolint:gosec // Process IDs fit in 32 bits.
	if err != nil {
		return
	}

	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}

		info, readErr := proc.MemoryInfoWithContext(ctx)
		if readErr != nil {
			continue
		}

		if info.RSS > limit {
			stop(fmt.Errorf("%w of %d MiB", ErrMemoryLimit, limit>>20))

			return
		}
	}
}
