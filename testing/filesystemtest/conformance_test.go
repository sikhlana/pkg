package filesystemtest_test

import (
	"context"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/spf13/afero"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/filesystem"
	"go.saifmahmud.name/pkg/testing/filesystemtest"
)

// brokenEnv is set in the subprocess where TestConformanceFailsABrokenDriver runs the suite against broken drivers.
const brokenEnv = "FILESYSTEMTEST_BROKEN_DRIVERS"

// rerunTimeout bounds a subprocess, under go test's own timeout.
const rerunTimeout = 5 * time.Minute

// caseLimit is the longest any case may take, however broken the driver: a call that never returns has 5s, and so does
// closing the disk after it.
const caseLimit = 15 * time.Second

// callLimit is the longest any case may take whose calls to the driver all return.
const callLimit = 5 * time.Second

// narrow is how many cases a broken driver may fail and still be one that's for them.
const narrow = 3

// The suite's cases, as go test names them.
const (
	caseOpening     = "a_driver_works_once_its_opening_is_over,_and_opens_again"
	caseNames       = "names_mean_the_same"
	caseReads       = "a_file_reads_and_seeks_as_io_says"
	caseFlags       = "a_file_opens_as_its_flags_say"
	caseWrites      = "a_file_writes_where_it_is"
	caseOffsets     = "a_file_writes_at_an_offset"
	caseTruncates   = "a_file_is_cut_short_and_extended"
	caseSyncs       = "a_file_is_synced"
	caseCopies      = "a_file_copies_between_disks"
	caseIO          = "a_file_works_with_every_function_of_io"
	caseAppends     = "appending_never_overwrites"
	caseName        = "a_file's_name_can_be_given_back"
	caseMissing     = "what's_missing_is_reported_as_missing"
	caseParent      = "nothing_is_created_without_its_parent"
	caseUnderFile   = "nothing_is_created_under_a_file"
	casePermissions = "only_permissions_count_in_a_new_file's_mode"
	caseMode        = "a_mode_is_changed"
	caseTimes       = "times_are_changed"
	caseOwners      = "owners_are_changed"
	caseFailed      = "a_failed_write_is_never_a_success"
	caseExclusive   = "creating_exclusively_tells_who_was_first"
	caseDirectory   = "a_directory_isn't_a_file"
	caseRemoved     = "a_tree_is_removed"
	caseAgain       = "doing_it_again_changes_nothing"
	caseMoves       = "renaming_moves_a_file"
	caseReplaces    = "renaming_replaces_a_file"
	caseUnderReader = "a_file_under_a_reader_is_replaced_whole"
	caseOutlives    = "an_open_file_outlives_its_name"
	caseRefuses     = "renaming_refuses_a_directory's_place"
	caseMovesTree   = "renaming_a_directory_moves_all_of_it"
	caseListings    = "listings_are_whole_and_in_order"
	caseMany        = "a_directory_holds_many_files"
	casePatterns    = "a_pattern_finds_names"
	caseKnown       = "what's_known_of_a_file_is_as_it_was"
	caseWalks       = "walking_visits_everything_in_order"
	caseLinks       = "links_are_never_followed_by_accident"
	caseConcurrent  = "a_disk_is_safe_for_concurrent_use"
)

// allCases returns every case of the suite.
func allCases() []string {
	return []string{
		caseOpening,
		caseNames,
		caseReads,
		caseFlags,
		caseWrites,
		caseOffsets,
		caseTruncates,
		caseSyncs,
		caseCopies,
		caseIO,
		caseAppends,
		caseName,
		caseMissing,
		caseParent,
		caseUnderFile,
		casePermissions,
		caseMode,
		caseTimes,
		caseOwners,
		caseFailed,
		caseExclusive,
		caseDirectory,
		caseRemoved,
		caseAgain,
		caseMoves,
		caseReplaces,
		caseUnderReader,
		caseOutlives,
		caseRefuses,
		caseMovesTree,
		caseListings,
		caseMany,
		casePatterns,
		caseKnown,
		caseWalks,
		caseLinks,
		caseConcurrent,
	}
}

// readingCases returns the cases that read a file to its end.
func readingCases() []string {
	others := []string{
		caseName, casePermissions, caseTimes, caseOwners, caseListings, caseMany, casePatterns, caseKnown, caseWalks,
		caseLinks,
	}

	return slices.DeleteFunc(allCases(), func(name string) bool { return slices.Contains(others, name) })
}

// tally counts how often each driver the suite was given is opened and closed.
type tally struct {
	mu      sync.Mutex
	drivers []*counted
}

// counted is a driver that's counted in a tally.
type counted struct {
	filesystem.Driver

	opened, closed int
}

func (c *counted) Open(ctx context.Context) (afero.Fs, error) {
	files, err := c.Driver.Open(ctx)
	if err == nil {
		c.opened++
	}

	return files, err
}

func (c *counted) Close(ctx context.Context) error {
	c.closed++

	return c.Driver.Close(ctx)
}

// add returns d counted.
func (y *tally) add(d filesystem.Driver) filesystem.Driver {
	y.mu.Lock()
	defer y.mu.Unlock()

	c := &counted{Driver: d}
	y.drivers = append(y.drivers, c)

	return c
}

// misused returns how many drivers weren't opened, or weren't closed as often as they were opened.
func (y *tally) misused() int {
	y.mu.Lock()
	defer y.mu.Unlock()

	n := 0

	for _, c := range y.drivers {
		if c.opened == 0 || c.closed != c.opened {
			n++
		}
	}

	return n
}

func TestConformanceOfOurDrivers(t *testing.T) {
	t.Parallel()

	for name, newDriver := range map[string]func(t *testing.T) filesystem.Driver{
		"local":  newLocal,
		"memory": func(*testing.T) filesystem.Driver { return filesystem.NewMemory() },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var given tally

			filesystemtest.Conformance(t, func(t *testing.T) filesystem.Driver {
				t.Helper()

				return given.add(newDriver(t))
			})

			assert.Len(t, given.drivers, len(allCases()), "each case has a driver of its own")
			assert.Zero(t, given.misused(), "every driver is closed as often as it's opened")
		})
	}
}

func TestConformanceOfGoodDrivers(t *testing.T) {
	t.Parallel()

	for name, newDriver := range goodDrivers() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			filesystemtest.Conformance(t, newDriver)
		})
	}
}

func TestConformanceOfSlowDrivers(t *testing.T) {
	t.Parallel()

	if testing.Short() {
		t.Skip("makes thousands of calls that take their time; skipped under -short")
	}

	for name, newDriver := range slowDrivers() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			filesystemtest.Conformance(t, newDriver)
		})
	}
}

func TestConformanceSaysWhatItDidNotCheck(t *testing.T) {
	t.Parallel()

	if testing.Short() {
		t.Skip("re-runs the test binary; skipped under -short")
	}

	out, err := rerun(t, "-test.v", "-test.run=^TestConformanceOf(OurDrivers|GoodDrivers)$")
	require.NoError(t, err, out)

	for _, unsupported := range []string{
		"writing at an offset", "cutting a file short", "extending a file", "appending", "syncing", "changing modes",
		"changing a directory's mode", "changing the special bits of a mode", "changing owners",
		"changing a directory's owners", "changing times", "changing a directory's times", "replacing a file by renaming",
	} {
		assert.Contains(t, out, "not supported: "+unsupported+"\n")
	}

	assert.Contains(t, out, "not checked: changing owners, which the system can't do for the IDs the suite gives")
	assert.Contains(t, out, "--- SKIP: TestConformanceOfOurDrivers/memory/"+caseLinks)
	assert.Contains(t, out, "links weren't checked: the driver's filesystem isn't an afero.Linker")
	assert.Contains(t, out, "links weren't checked: the driver's filesystem can't make one")
	assert.Contains(t, out, "--- PASS: TestConformanceOfOurDrivers/local/"+caseLinks)
}

func TestConformanceFailsABrokenDriver(t *testing.T) {
	t.Parallel()

	if testing.Short() {
		t.Skip("re-runs the test binary; skipped under -short")
	}

	if os.Getenv(brokenEnv) != "" {
		for _, b := range brokenDrivers() {
			t.Run(b.kind, b.run)
		}

		return
	}

	out, err := rerun(t, "-test.run=^TestConformanceFailsABrokenDriver$", "-test.count=1")
	require.Error(t, err, "the suite passed every broken driver:\n%s", out)
	require.NotContains(t, out, "panic: ", "the suite crashed")
	require.NotContains(t, out, "DATA RACE")

	outs := byDriver(out)
	covered := map[string]bool{}

	for _, b := range brokenDrivers() {
		if len(b.fails) <= narrow {
			for _, name := range b.fails {
				covered[name] = true
			}
		}

		t.Run(b.kind, func(t *testing.T) {
			t.Parallel()

			b.assertCaught(t, outs[strings.ReplaceAll(b.kind, " ", "_")])
		})
	}

	for _, name := range allCases() {
		assert.True(t, covered[name], "no broken driver is for %s", name)
	}
}

// run runs the suite over drivers of the kind, and prints how many of them weren't closed.
func (b brokenDriver) run(t *testing.T) {
	t.Parallel()

	var given tally

	filesystemtest.Conformance(t, func(t *testing.T) filesystem.Driver {
		t.Helper()

		return given.add(b.driver(t))
	})
	t.Logf("%d drivers given, %d not closed as often as opened", len(given.drivers), given.misused())
}

// assertCaught fails t unless the suite failed the driver as it should, going by what it printed.
func (b brokenDriver) assertCaught(t *testing.T, printed string) {
	t.Helper()

	failed := failures(t, printed)
	require.NotEmpty(t, failed, "the suite passed a driver with %s", b.kind)

	limit := callLimit

	if b.hangs {
		limit = caseLimit
	}

	for name, took := range failed {
		assert.Less(t, took, limit, "how long %s took", name)
	}

	for _, name := range b.mayFail {
		delete(failed, name)
	}

	assert.ElementsMatch(t, b.fails, slices.Collect(maps.Keys(failed)), "the cases that fail:\n%s", printed)
	assert.Contains(t, printed, b.mentions)
	assert.Contains(t, printed, fmt.Sprintf("%d drivers given, 0 not closed as often as opened", len(allCases())))

	if b.omits != "" {
		assert.NotContains(t, printed, b.omits)
	}
}

// rerun runs the test binary in a subprocess with args, where drivers can be broken, and returns what it printed, failing
// t when it doesn't finish within rerunTimeout.
func rerun(t *testing.T, args ...string) (string, error) {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), rerunTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, os.Args[0], append(args, "-test.timeout="+rerunTimeout.String())...)
	cmd.Env = append(os.Environ(), brokenEnv+"=1")

	out, err := cmd.CombinedOutput()
	require.NoError(t, ctx.Err(), "the suite didn't finish within %s:\n%s", rerunTimeout, out)

	return string(out), err
}

// byDriver returns what was printed for each broken driver, by its test's name. A failed test's line comes before all
// that it and its subtests printed, each level indented by four more spaces.
func byDriver(out string) map[string]string {
	heads := regexp.MustCompile(`(?m)^ {4}--- FAIL: TestConformanceFailsABrokenDriver/(\S+) `).
		FindAllStringSubmatchIndex(out, -1)

	outs := map[string]string{}

	for i, head := range heads {
		end := len(out)

		if i+1 < len(heads) {
			end = heads[i+1][0]
		}

		outs[out[head[2]:head[3]]] = out[head[0]:end]
	}

	return outs
}

// failures returns the cases that failed in what was printed for a broken driver, and how long each took.
func failures(t *testing.T, out string) map[string]time.Duration {
	t.Helper()

	failed := map[string]time.Duration{}

	for _, m := range regexp.MustCompile(`--- FAIL: TestConformanceFailsABrokenDriver/[^/\s]+/(\S+) \((\S+)\)`).
		FindAllStringSubmatch(out, -1) {
		took, err := time.ParseDuration(m[2])
		require.NoError(t, err)

		failed[m[1]] = took
	}

	return failed
}
