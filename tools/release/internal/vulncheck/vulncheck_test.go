package vulncheck_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"go.saifmahmud.name/pkg/tools/release/internal/vulncheck"
	"go.saifmahmud.name/pkg/tools/release/internal/workspace"
)

func TestRunScanErrorLeavesTheTrackerUntouched(t *testing.T) {
	// No expectations: any call fails the test.
	tracker := NewMockTracker(gomock.NewController(t))

	results, _, err := vulncheck.Run(t.Context(), vulncheck.Options{
		Jobs:      4,
		Workspace: workspaceOf(t, "cli", "kernel"),
		Run:       runs(map[string][]byte{"cli": nil}),
		Tracker:   tracker,
		RunURL:    runURL,
	})

	require.ErrorIs(t, err, vulncheck.ErrIncomplete)
	assert.Equal(t, []vulncheck.Result{{Dir: "cli"}}, results, "the completed scans, for an incomplete report")
}

func TestRunReconciles(t *testing.T) {
	tracker := NewMockTracker(gomock.NewController(t))

	tracker.EXPECT().Find(gomock.Any(), vulncheck.Label).Return(vulncheck.Issue{}, false, nil)

	results, outcome, err := vulncheck.Run(t.Context(), vulncheck.Options{
		Jobs:      4,
		Workspace: workspaceOf(t, "cli"),
		Run:       runs(map[string][]byte{"cli": nil}),
		Tracker:   tracker,
	})
	require.NoError(t, err)

	assert.Equal(t, []vulncheck.Result{{Dir: "cli"}}, results)
	assert.Equal(t, vulncheck.ActionNone, outcome.Action)
}

func TestRunWithoutATrackerOnlyScans(t *testing.T) {
	results, outcome, err := vulncheck.Run(t.Context(), vulncheck.Options{
		Jobs:      4,
		Workspace: workspaceOf(t, "cli"),
		Run:       runs(map[string][]byte{"cli": recorded(t)}),
	})
	require.NoError(t, err)

	assert.Equal(t, []vulncheck.Result{{Dir: "cli", Advisories: []vulncheck.Advisory{reachable}}}, results)
	assert.Equal(t, vulncheck.Outcome{}, outcome)
}

func TestRunScansBinariesBesideTheModules(t *testing.T) {
	tracker := NewMockTracker(gomock.NewController(t))

	var body string

	tracker.EXPECT().Find(gomock.Any(), vulncheck.Label).Return(vulncheck.Issue{}, false, nil)
	tracker.EXPECT().EnsureLabel(gomock.Any(), vulncheck.Label).Return(nil)
	tracker.EXPECT().Create(gomock.Any(), gomock.Any(), gomock.Any(), vulncheck.Label).
		DoAndReturn(func(_ context.Context, _, b, _ string) (int, error) {
			body = b

			return 7, nil
		})

	results, _, err := vulncheck.Run(t.Context(), vulncheck.Options{
		Jobs:      4,
		Workspace: workspaceOf(t, "cli"),
		Run:       runs(map[string][]byte{"cli": nil}),
		Binaries:  []vulncheck.Binary{{Name: "buf", Path: "/tools/buf"}},
		RunBinary: func(context.Context, string) ([]byte, error) { return recordedBinary(t), nil },
		Tracker:   tracker,
	})
	require.NoError(t, err)

	assert.Equal(t, []vulncheck.Result{{Dir: "cli"}, {Dir: "tool:buf", Advisories: bufAdvisories}}, results)
	assert.Contains(t, body, "govulncheck scanned 2 modules and tools: cli, tool:buf.")
	assert.Contains(t, body, "2 vulnerabilities found in 1 module or tool.")
	assert.Contains(t, body, "### tool:buf\n\nVulnerable symbols the binary links, reachable or not")
	assert.Contains(t, body, "### tool:buf\n")
	assert.Contains(t, body, "tool:buf:GO-2026-6860+fix", "the marker keys the tool apart from modules")
	assert.Contains(t, body, "[GO-2026-6860](https://pkg.go.dev/vuln/GO-2026-6860)")
}

func TestRunFailedBinaryScanIsIncomplete(t *testing.T) {
	// No expectations: any call fails the test.
	tracker := NewMockTracker(gomock.NewController(t))

	results, _, err := vulncheck.Run(t.Context(), vulncheck.Options{
		Jobs:      4,
		Workspace: workspaceOf(t, "cli"),
		Run:       runs(map[string][]byte{"cli": recorded(t)}),
		Binaries:  []vulncheck.Binary{{Name: "buf", Path: "/tools/buf"}},
		RunBinary: func(context.Context, string) ([]byte, error) { return nil, errScan },
		Tracker:   tracker,
	})

	require.ErrorIs(t, err, vulncheck.ErrIncomplete)
	require.ErrorContains(t, err, "scanning tool:buf")
	assert.Equal(t, []vulncheck.Result{{Dir: "cli", Advisories: []vulncheck.Advisory{reachable}}}, results,
		"the modules' findings still show, for an incomplete report")
}

// workspaceOf returns a workspace rooted in a temporary directory with a library module in each of dirs and no tools.
func workspaceOf(t *testing.T, dirs ...string) workspace.Workspace {
	t.Helper()

	modules := make([]workspace.Module, 0, len(dirs))

	for _, dir := range dirs {
		modules = append(modules, workspace.Module{Dir: dir})
	}

	return workspace.Workspace{Root: t.TempDir(), Modules: modules}
}
