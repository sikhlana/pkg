package publish_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"go.saifmahmud.name/pkg/tools/release/internal/fixture"
	"go.saifmahmud.name/pkg/tools/release/internal/git"
	"go.saifmahmud.name/pkg/tools/release/internal/parallel"
	"go.saifmahmud.name/pkg/tools/release/internal/publish"
	"go.saifmahmud.name/pkg/tools/release/internal/workspace"
)

var errGitHub = errors.New("github unavailable")

// newAnnouncer returns an Announcer that fails the test on any announcement it doesn't expect.
func newAnnouncer(t *testing.T) *MockAnnouncer {
	t.Helper()

	return NewMockAnnouncer(gomock.NewController(t))
}

// setup returns a repository with logger released at 0.3.0 and metrics at 0.1.0 on main.
func setup(t *testing.T) fixture.Repo {
	t.Helper()

	f := fixture.New(t)
	f.AddModule("logger", "0.3.0")
	f.AddModule("metrics", "0.1.0")
	f.Commit("Release logger and metrics")
	f.Tag("logger/v0.3.0")
	f.Tag("metrics/v0.1.0")

	return f
}

func run(
	t *testing.T,
	f fixture.Repo,
	sha string,
	releases publish.Releases,
	p publish.Announcer,
) ([]publish.Outcome, error) {
	t.Helper()

	repo, err := git.Open(t.Context(), f.Root)
	require.NoError(t, err)

	ws, err := workspace.Load(f.Root)
	require.NoError(t, err)

	return publish.Run(t.Context(), publish.Options{
		Repo:      repo,
		Workspace: ws,
		SHA:       sha,
		Releases:  releases,
		Proxy:     p,
		Jobs:      4,
	})
}

func TestOneModuleBumped(t *testing.T) {
	f := setup(t)
	f.Write("logger/extra.go", "package logger\n")
	f.Write("logger/VERSION", "0.4.0\n")
	sha := f.Commit("Add extra to logger (#2)")

	releases := NewMockReleases(gomock.NewController(t))
	releases.EXPECT().Exists(gomock.Any(), "logger/v0.4.0").Return(false, nil)
	releases.EXPECT().Exists(gomock.Any(), "metrics/v0.1.0").Return(true, nil)
	releases.EXPECT().Create(gomock.Any(), publish.Release{
		Tag:    "logger/v0.4.0",
		Target: sha,
		Notes:  "- Add extra to logger (#2)\n",
	}).Return(nil)

	p := newAnnouncer(t)
	p.EXPECT().Announce(gomock.Any(), fixture.ModulePrefix+"/logger", "v0.4.0").Return(nil)

	outcomes, err := run(t, f, sha, releases, p)
	require.NoError(t, err)

	assert.Equal(t, []publish.Outcome{
		{Dir: "logger", Tag: "logger/v0.4.0", Status: publish.StatusCreated},
		{Dir: "metrics", Tag: "metrics/v0.1.0", Status: publish.StatusReleased},
	}, outcomes)
}

func TestSeveralModulesBumped(t *testing.T) {
	f := setup(t)
	f.Write("logger/VERSION", "0.3.1\n")
	f.Write("metrics/VERSION", "0.1.1\n")
	sha := f.Commit("Bump both")

	releases := NewMockReleases(gomock.NewController(t))
	releases.EXPECT().Exists(gomock.Any(), gomock.Any()).Return(false, nil).Times(2)
	releases.EXPECT().Create(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, r publish.Release) error {
			assert.Equal(t, sha, r.Target)
			return nil
		}).Times(2)

	p := newAnnouncer(t)
	p.EXPECT().Announce(gomock.Any(), fixture.ModulePrefix+"/logger", "v0.3.1").Return(nil)
	p.EXPECT().Announce(gomock.Any(), fixture.ModulePrefix+"/metrics", "v0.1.1").Return(nil)

	outcomes, err := run(t, f, sha, releases, p)
	require.NoError(t, err)

	require.Len(t, outcomes, 2)
	assert.Equal(t, "logger/v0.3.1", outcomes[0].Tag)
	assert.Equal(t, "metrics/v0.1.1", outcomes[1].Tag)
	assert.Equal(t, publish.StatusCreated, outcomes[0].Status)
	assert.Equal(t, publish.StatusCreated, outcomes[1].Status)
}

func TestRerunChangesNothing(t *testing.T) {
	f := setup(t)
	sha := f.Git("rev-parse", "HEAD")

	releases := NewMockReleases(gomock.NewController(t))
	releases.EXPECT().Exists(gomock.Any(), gomock.Any()).Return(true, nil).Times(2)

	outcomes, err := run(t, f, sha, releases, newAnnouncer(t))
	require.NoError(t, err)

	for _, o := range outcomes {
		assert.Equal(t, publish.StatusReleased, o.Status)
	}
}

func TestMissedReleaseIsRepaired(t *testing.T) {
	f := setup(t)
	f.Write("logger/VERSION", "0.4.0\n")
	f.Commit("Bump logger (#2)")
	f.Write("docs/notes.md", "notes\n")
	later := f.Commit("Add notes (#3)")

	releases := NewMockReleases(gomock.NewController(t))
	releases.EXPECT().Exists(gomock.Any(), "logger/v0.4.0").Return(false, nil)
	releases.EXPECT().Exists(gomock.Any(), "metrics/v0.1.0").Return(true, nil)
	releases.EXPECT().Create(gomock.Any(), publish.Release{
		Tag:    "logger/v0.4.0",
		Target: later,
		Notes:  "- Bump logger (#2)\n",
	}).Return(nil)

	p := newAnnouncer(t)
	p.EXPECT().Announce(gomock.Any(), fixture.ModulePrefix+"/logger", "v0.4.0").Return(nil)

	_, err := run(t, f, later, releases, p)
	require.NoError(t, err)
}

func TestTagWithoutRelease(t *testing.T) {
	f := setup(t)
	f.Write("logger/VERSION", "0.4.0\n")
	f.Commit("Bump logger (#2)")
	f.Tag("logger/v0.4.0")
	f.Write("docs/notes.md", "notes\n")
	later := f.Commit("Add notes (#3)")

	releases := NewMockReleases(gomock.NewController(t))
	releases.EXPECT().Exists(gomock.Any(), "logger/v0.4.0").Return(false, nil)
	releases.EXPECT().Exists(gomock.Any(), "metrics/v0.1.0").Return(true, nil)
	releases.EXPECT().Create(gomock.Any(), publish.Release{
		Tag:   "logger/v0.4.0",
		Notes: "- Bump logger (#2)\n",
	}).Return(nil)

	p := newAnnouncer(t)
	p.EXPECT().Announce(gomock.Any(), fixture.ModulePrefix+"/logger", "v0.4.0").Return(nil)

	outcomes, err := run(t, f, later, releases, p)
	require.NoError(t, err)
	assert.Equal(t, publish.StatusCreated, outcomes[0].Status)
}

func TestNotesExcludeOtherModules(t *testing.T) {
	f := setup(t)
	f.AddModule("logger/sub", "0.1.0")
	f.Commit("Add logger/sub")
	f.Tag("logger/sub/v0.1.0")
	f.Write("logger/a.go", "package logger\n")
	f.Commit("Change logger (#2)")
	f.Write("metrics/a.go", "package metrics\n")
	f.Commit("Change metrics (#3)")
	f.Write("logger/sub/a.go", "package sub\n")
	f.Commit("Change logger/sub (#4)")
	f.Write("logger/VERSION", "0.3.1\n")
	sha := f.Commit("Bump logger (#5)")

	releases := NewMockReleases(gomock.NewController(t))
	releases.EXPECT().Exists(gomock.Any(), "logger/v0.3.1").Return(false, nil)
	releases.EXPECT().Exists(gomock.Any(), gomock.Any()).Return(true, nil).Times(2)
	releases.EXPECT().Create(gomock.Any(), publish.Release{
		Tag:    "logger/v0.3.1",
		Target: sha,
		Notes:  "- Bump logger (#5)\n- Change logger (#2)\n",
	}).Return(nil)

	p := newAnnouncer(t)
	p.EXPECT().Announce(gomock.Any(), fixture.ModulePrefix+"/logger", "v0.3.1").Return(nil)

	_, err := run(t, f, sha, releases, p)
	require.NoError(t, err)
}

func TestFirstReleaseListsEveryCommit(t *testing.T) {
	f := fixture.New(t)
	f.AddModule("logger", "0.1.0")
	f.Commit("Add logger (#1)")
	f.Write("logger/a.go", "package logger\n")
	sha := f.Commit("Change logger (#2)")

	releases := NewMockReleases(gomock.NewController(t))
	releases.EXPECT().Exists(gomock.Any(), "logger/v0.1.0").Return(false, nil)
	releases.EXPECT().Create(gomock.Any(), publish.Release{
		Tag:    "logger/v0.1.0",
		Target: sha,
		Notes:  "- Change logger (#2)\n- Add logger (#1)\n",
	}).Return(nil)

	p := newAnnouncer(t)
	p.EXPECT().Announce(gomock.Any(), fixture.ModulePrefix+"/logger", "v0.1.0").Return(nil)

	_, err := run(t, f, sha, releases, p)
	require.NoError(t, err)
}

func TestNoModulesCallsNoAPI(t *testing.T) {
	f := fixture.New(t)
	sha := f.Git("rev-parse", "HEAD")

	outcomes, err := run(t, f, sha, NewMockReleases(gomock.NewController(t)), newAnnouncer(t))
	require.NoError(t, err)
	assert.Empty(t, outcomes)
	assert.Contains(t, publish.Markdown(outcomes), "No library modules.")
}

func TestOneFailureDoesntStopTheOthers(t *testing.T) {
	f := setup(t)
	f.AddModule("cache", "v0.1.0")
	f.Write("logger/VERSION", "0.3.1\n")
	f.Write("metrics/VERSION", "0.1.1\n")
	sha := f.Commit("Bump")

	releases := NewMockReleases(gomock.NewController(t))
	releases.EXPECT().Exists(gomock.Any(), gomock.Any()).Return(false, nil).Times(2)
	releases.EXPECT().Create(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, r publish.Release) error {
			if r.Tag == "logger/v0.3.1" {
				return errGitHub
			}

			return nil
		}).Times(2)

	p := newAnnouncer(t)
	p.EXPECT().Announce(gomock.Any(), fixture.ModulePrefix+"/metrics", "v0.1.1").Return(nil)

	outcomes, err := run(t, f, sha, releases, p)
	require.ErrorIs(t, err, errGitHub)
	require.ErrorContains(t, err, "publishing cache: reading cache/VERSION")

	require.Len(t, outcomes, 3)
	assert.Equal(t, publish.StatusFailed, outcomes[0].Status)
	assert.Equal(t, publish.StatusFailed, outcomes[1].Status)
	assert.Equal(t, publish.StatusCreated, outcomes[2].Status)

	summary := publish.Markdown(outcomes)
	assert.Contains(t, summary, "| logger | logger/v0.3.1 | failed: github unavailable |")
	assert.Contains(t, summary, "| metrics | metrics/v0.1.1 | created |")
}

func TestProxyFailureIsOnlyAWarning(t *testing.T) {
	f := setup(t)
	f.Write("logger/VERSION", "0.3.1\n")
	sha := f.Commit("Bump logger")

	releases := NewMockReleases(gomock.NewController(t))
	releases.EXPECT().Exists(gomock.Any(), "logger/v0.3.1").Return(false, nil)
	releases.EXPECT().Exists(gomock.Any(), "metrics/v0.1.0").Return(true, nil)
	releases.EXPECT().Create(gomock.Any(), gomock.Any()).Return(nil)

	p := newAnnouncer(t)
	p.EXPECT().Announce(gomock.Any(), fixture.ModulePrefix+"/logger", "v0.3.1").
		Return(fmt.Errorf("requesting logger: %w 404 Not Found: not found", publish.ErrProxyStatus))

	outcomes, err := run(t, f, sha, releases, p)
	require.NoError(t, err)

	assert.Equal(t, publish.StatusCreated, outcomes[0].Status)
	require.ErrorIs(t, outcomes[0].ProxyErr, publish.ErrProxyStatus)
	assert.Contains(t, publish.Markdown(outcomes), "created; module proxy not updated")
}

func TestMajorMismatchIsRefused(t *testing.T) {
	f := setup(t)
	f.Write("logger/VERSION", "2.0.0\n")
	sha := f.Commit("Bump logger to 2.0.0 in place")

	releases := NewMockReleases(gomock.NewController(t))
	releases.EXPECT().Exists(gomock.Any(), "metrics/v0.1.0").Return(true, nil)

	outcomes, err := run(t, f, sha, releases, newAnnouncer(t))
	require.ErrorIs(t, err, publish.ErrPathMajor)

	assert.Equal(t, publish.StatusFailed, outcomes[0].Status)
	assert.Empty(t, outcomes[0].Tag)
}

func TestMajorVersionDirectoryRelease(t *testing.T) {
	f := setup(t)
	f.AddModule("logger/v2", "2.0.0")
	f.Write("logger/a.go", "package logger\n")
	f.Write("logger/VERSION", "0.3.1\n")
	sha := f.Commit("Add logger/v2 (#2)")

	releases := NewMockReleases(gomock.NewController(t))
	releases.EXPECT().Exists(gomock.Any(), "logger/v0.3.1").Return(false, nil)
	releases.EXPECT().Exists(gomock.Any(), "logger/v2.0.0").Return(false, nil)
	releases.EXPECT().Exists(gomock.Any(), "metrics/v0.1.0").Return(true, nil)
	releases.EXPECT().Create(gomock.Any(), publish.Release{
		Tag:    "logger/v0.3.1",
		Target: sha,
		Notes:  "- Add logger/v2 (#2)\n",
	}).Return(nil)
	releases.EXPECT().Create(gomock.Any(), publish.Release{
		Tag:    "logger/v2.0.0",
		Target: sha,
		Notes:  "- Add logger/v2 (#2)\n",
	}).Return(nil)

	// Announcements run concurrently, in any order.
	p := newAnnouncer(t)
	p.EXPECT().Announce(gomock.Any(), fixture.ModulePrefix+"/logger", "v0.3.1").Return(nil)
	p.EXPECT().Announce(gomock.Any(), fixture.ModulePrefix+"/logger/v2", "v2.0.0").Return(nil)

	outcomes, err := run(t, f, sha, releases, p)
	require.NoError(t, err)

	assert.Equal(t, "logger/v2.0.0", outcomes[1].Tag)
}

func TestLaterMajorDoesntBecomeThePreviousRelease(t *testing.T) {
	f := setup(t)
	f.AddModule("logger/v2", "2.0.0")
	f.Commit("Add logger/v2 (#2)")
	f.Tag("logger/v2.0.0")
	f.Write("logger/a.go", "package logger\n")
	f.Write("logger/VERSION", "0.3.1\n")
	sha := f.Commit("Change logger (#3)")

	releases := NewMockReleases(gomock.NewController(t))
	releases.EXPECT().Exists(gomock.Any(), "logger/v0.3.1").Return(false, nil)
	releases.EXPECT().Exists(gomock.Any(), gomock.Any()).Return(true, nil).Times(2)
	releases.EXPECT().Create(gomock.Any(), publish.Release{
		Tag:    "logger/v0.3.1",
		Target: sha,
		Notes:  "- Change logger (#3)\n",
	}).Return(nil)

	p := newAnnouncer(t)
	p.EXPECT().Announce(gomock.Any(), fixture.ModulePrefix+"/logger", "v0.3.1").Return(nil)

	_, err := run(t, f, sha, releases, p)
	require.NoError(t, err)
}

func TestSkippedVersionIsReported(t *testing.T) {
	f := setup(t)
	f.Write("logger/VERSION", "0.4.0\n")
	f.Commit("Bump logger to 0.4.0 (#2)")
	f.Write("logger/VERSION", "0.5.0\n")
	sha := f.Commit("Bump logger to 0.5.0 (#3)")

	releases := NewMockReleases(gomock.NewController(t))
	releases.EXPECT().Exists(gomock.Any(), "logger/v0.5.0").Return(false, nil)
	releases.EXPECT().Exists(gomock.Any(), "metrics/v0.1.0").Return(true, nil)
	releases.EXPECT().Create(gomock.Any(), gomock.Any()).Return(nil)

	p := newAnnouncer(t)
	p.EXPECT().Announce(gomock.Any(), fixture.ModulePrefix+"/logger", "v0.5.0").Return(nil)

	outcomes, err := run(t, f, sha, releases, p)
	require.NoError(t, err)

	assert.Equal(t, []string{"v0.4.0"}, outcomes[0].Skipped)
	assert.Equal(t,
		"logger: VERSION held v0.4.0 after its previous release, but they were never released; "+
			"logger/v0.5.0 includes their changes",
		outcomes[0].SkippedWarning())
	assert.Contains(t, publish.Markdown(outcomes), "| logger | logger/v0.5.0 | created; never released: v0.4.0 |")
	assert.Empty(t, outcomes[1].SkippedWarning())
}

func TestReleasesAreCreatedOneAtATimeInModuleOrder(t *testing.T) {
	f := setup(t)
	f.AddModule("cache", "0.1.0")
	f.Write("logger/VERSION", "0.3.1\n")
	f.Write("metrics/VERSION", "0.1.1\n")
	sha := f.Commit("Bump")

	var (
		guard   serialGuard
		mu      sync.Mutex
		created []string
	)

	releases := NewMockReleases(gomock.NewController(t))
	releases.EXPECT().Exists(gomock.Any(), gomock.Any()).Return(false, nil).Times(3)
	releases.EXPECT().Create(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, r publish.Release) error {
			defer guard.enter()()

			mu.Lock()

			created = append(created, r.Tag)
			mu.Unlock()

			return nil
		}).Times(3)

	p := newAnnouncer(t)
	p.EXPECT().Announce(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil).Times(3)

	_, err := run(t, f, sha, releases, p)
	require.NoError(t, err)

	assert.False(t, guard.overlapped.Load(), "two releases were created at once")
	assert.Equal(t, []string{"cache/v0.1.0", "logger/v0.3.1", "metrics/v0.1.1"}, created)
}

func TestAnnouncementsFollowEveryCreate(t *testing.T) {
	f := setup(t)
	f.Write("logger/VERSION", "0.3.1\n")
	f.Write("metrics/VERSION", "0.1.1\n")
	sha := f.Commit("Bump both")

	metricsCreated := make(chan struct{})

	releases := NewMockReleases(gomock.NewController(t))
	releases.EXPECT().Exists(gomock.Any(), gomock.Any()).Return(false, nil).Times(2)
	releases.EXPECT().Create(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, r publish.Release) error {
			if r.Tag == "metrics/v0.1.1" {
				close(metricsCreated)
			}

			return nil
		}).Times(2)

	// An announcement arriving before metrics' release exists, the last to be created, fails.
	p := newAnnouncer(t)
	p.EXPECT().Announce(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(context.Context, string, string) error {
			select {
			case <-metricsCreated:
				return nil
			default:
				return errors.New("announced before every release was created")
			}
		}).Times(2)

	outcomes, err := run(t, f, sha, releases, p)
	require.NoError(t, err)

	require.Len(t, outcomes, 2)
	assert.NoError(t, outcomes[0].ProxyErr)
	assert.NoError(t, outcomes[1].ProxyErr)
}

func TestLookupsRunOneAtATimeInModuleOrder(t *testing.T) {
	f := setup(t)
	f.AddModule("cache", "0.1.0")
	sha := f.Commit("Add cache")

	var (
		guard  serialGuard
		mu     sync.Mutex
		looked []string
	)

	releases := NewMockReleases(gomock.NewController(t))
	releases.EXPECT().Exists(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, tag string) (bool, error) {
			defer guard.enter()()

			mu.Lock()

			looked = append(looked, tag)
			mu.Unlock()

			return true, nil
		}).Times(3)

	_, err := run(t, f, sha, releases, newAnnouncer(t))
	require.NoError(t, err)

	assert.False(t, guard.overlapped.Load(), "two lookups ran at once")
	assert.Equal(t, []string{"cache/v0.1.0", "logger/v0.3.0", "metrics/v0.1.0"}, looked)
}

func TestCancelledAnnouncementIsOnlyAWarning(t *testing.T) {
	f := setup(t)
	f.Write("logger/VERSION", "0.3.1\n")
	f.Write("metrics/VERSION", "0.1.1\n")
	sha := f.Commit("Bump both")

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	releases := NewMockReleases(gomock.NewController(t))
	releases.EXPECT().Exists(gomock.Any(), gomock.Any()).Return(false, nil).Times(2)
	releases.EXPECT().Create(gomock.Any(), gomock.Any()).DoAndReturn(
		func(context.Context, publish.Release) error {
			// The release exists; the run is interrupted before announcing it.
			cancel()

			return nil
		}).Times(2)

	repo, err := git.Open(t.Context(), f.Root)
	require.NoError(t, err)

	ws, err := workspace.Load(f.Root)
	require.NoError(t, err)

	outcomes, err := publish.Run(ctx, publish.Options{
		Repo:      repo,
		Workspace: ws,
		SHA:       sha,
		Releases:  releases,
		Proxy:     newAnnouncer(t),
		Jobs:      4,
	})

	// The missing announcements are warnings, but the interruption itself fails the run.
	require.ErrorIs(t, err, context.Canceled)
	require.ErrorContains(t, err, "publishing interrupted")
	require.Len(t, outcomes, 2)

	assert.Equal(t, publish.StatusCreated, outcomes[0].Status)
	require.ErrorIs(t, outcomes[0].ProxyErr, parallel.ErrNotRun)
	require.ErrorContains(t, outcomes[0].ProxyErr, "announcing "+fixture.ModulePrefix+"/logger@v0.3.1: not run")
	assert.Equal(t, publish.StatusCreated, outcomes[1].Status)
	require.ErrorIs(t, outcomes[1].ProxyErr, parallel.ErrNotRun)
	require.ErrorContains(t, outcomes[1].ProxyErr, "announcing "+fixture.ModulePrefix+"/metrics@v0.1.1: not run")
}

// serialGuard records whether two calls overlap. A call holds the guard for a moment, so a call made concurrently finds
// it taken rather than slipping through between two quick calls.
type serialGuard struct {
	held       atomic.Bool
	overlapped atomic.Bool
}

// enter takes the guard, noting an overlap when it's already held, and returns the function that releases it.
func (g *serialGuard) enter() func() {
	if !g.held.CompareAndSwap(false, true) {
		g.overlapped.Store(true)

		return func() {}
	}

	// Long enough for a concurrent call to arrive; serial calls only pay it once each.
	time.Sleep(20 * time.Millisecond)

	return func() { g.held.Store(false) }
}

func TestSerialGuardCatchesOverlap(t *testing.T) {
	var (
		guard serialGuard
		wg    sync.WaitGroup
	)

	for range 2 {
		wg.Go(func() { defer guard.enter()() })
	}

	wg.Wait()

	assert.True(t, guard.overlapped.Load(), "two concurrent calls went unnoticed")
}
