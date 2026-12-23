package publish_test

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/mock/gomock"

	"go.saifmahmud.name/pkg/kernelrun"

	"go.saifmahmud.name/pkg/tools/release/internal/publish"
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
