package publish_test

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/mock/gomock"

	"go.saifmahmud.name/pkg/kernelrun"

	"go.saifmahmud.name/pkg/cmd/release/internal/publish"
)

// TestRunnerFailsWhenInterrupted cancels the caller's context while the runner looks up a release, as a signal would,
// and expects the app to fail rather than stop cleanly.
func TestRunnerFailsWhenInterrupted(t *testing.T) {
	t.Chdir(setup(t).Root)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	releases := NewMockReleases(gomock.NewController(t))
	releases.EXPECT().Exists(gomock.Any(), gomock.Any()).DoAndReturn(
		func(ctx context.Context, _ string) (bool, error) {
			cancel()
			<-ctx.Done()

			return false, ctx.Err()
		}).MinTimes(1)

	err := kernelrun.Run(ctx, kernelrun.Options{},
		fx.Supply(slog.New(slog.DiscardHandler)),
		fx.Provide(
			func() publish.Releases { return releases },
			func() publish.Announcer { return newAnnouncer(t) },
		),
		publish.WithRequest(publish.Request{Jobs: 1, Out: io.Discard, Getenv: func(string) string { return "" }}),
		publish.ProvideRunner(),
	)
	require.ErrorIs(t, err, kernelrun.ErrInterrupted)
	require.ErrorIs(t, err, context.Canceled)
}

// TestRunnerWarnsOnceWhenVisibilityCantBeRead publishes two versions in a repository GitHub won't describe, and one in
// a private repository, which is no warning at all.
func TestRunnerWarnsOnceWhenVisibilityCantBeRead(t *testing.T) {
	for name, tc := range map[string]struct {
		err      error
		warnings int
	}{
		"unreadable": {err: errGitHub, warnings: 1},
		"private":    {warnings: 0},
	} {
		t.Run(name, func(t *testing.T) {
			f, _, releases := bumpBoth(t)
			releases.EXPECT().Public(gomock.Any()).Return(false, tc.err)
			t.Chdir(f.Root)

			var out bytes.Buffer

			err := kernelrun.Run(t.Context(), kernelrun.Options{},
				fx.Supply(slog.New(slog.DiscardHandler)),
				fx.Provide(
					func() publish.Releases { return releases },
					func() publish.Announcer { return newAnnouncer(t) },
				),
				publish.WithRequest(publish.Request{Jobs: 1, Out: &out, Getenv: func(string) string { return "" }}),
				publish.ProvideRunner(),
			)
			require.NoError(t, err)

			assert.Contains(t, out.String(), "The new versions weren't announced to the module proxy")
			assert.Equal(t, tc.warnings, strings.Count(out.String(), "warning: "))
		})
	}
}
