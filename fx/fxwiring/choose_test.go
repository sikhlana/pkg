package fxwiring_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/fx/fxwiring"
)

func TestChoose(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		chosen   string
		declared []string
		want     string
		err      error
		message  string
	}{
		"one declared, none chosen": {
			declared: []string{"redis"},
			want:     "redis",
		},
		"one declared, chosen": {
			chosen:   "redis",
			declared: []string{"redis"},
			want:     "redis",
		},
		"several declared, one chosen": {
			chosen:   "local",
			declared: []string{"redis", "local"},
			want:     "local",
		},
		"declared twice, none chosen": {
			declared: []string{"redis", "redis"},
			want:     "redis",
		},
		"several declared, none chosen": {
			declared: []string{"redis", "local"},
			err:      fxwiring.ErrChoiceRequired,
			message:  "choice required: test: broadcast.backend is unset, and more than one backend is declared; declared: local, redis",
		},
		"nothing declared, none chosen": {
			err:     fxwiring.ErrNothingDeclared,
			message: "nothing declared: test: no backend is declared for broadcast.backend",
		},
		"nothing declared, one chosen": {
			chosen:  "redis",
			err:     fxwiring.ErrNothingDeclared,
			message: "nothing declared: test: no backend is declared for broadcast.backend",
		},
		"an undeclared choice": {
			chosen:   "local",
			declared: []string{"redis"},
			err:      fxwiring.ErrUndeclared,
			message:  `undeclared name: test: broadcast.backend "local" names no declared backend; declared: redis`,
		},
		"a choice matched exactly": {
			chosen:   "Redis",
			declared: []string{"redis"},
			err:      fxwiring.ErrUndeclared,
			message:  `undeclared name: test: broadcast.backend "Redis" names no declared backend; declared: redis`,
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			got, err := wiring.Choose("backend", "broadcast.backend", tc.chosen, tc.declared)

			if tc.err != nil {
				require.ErrorIs(t, err, tc.err)
				require.EqualError(t, err, tc.message)
				assert.Empty(t, got)

				return
			}

			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestChooseLeavesDeclaredAsGiven(t *testing.T) {
	t.Parallel()

	declared := []string{"redis", "local", "redis"}

	_, err := wiring.Choose("backend", "broadcast.backend", "", declared)

	require.ErrorIs(t, err, fxwiring.ErrChoiceRequired)
	assert.Equal(t, []string{"redis", "local", "redis"}, declared)
}

func TestChoosePanicsOnAnInvalidKind(t *testing.T) {
	t.Parallel()

	assert.PanicsWithValue(t, `fxwiring: Choose: invalid kind "Backend"`, func() {
		_, _ = wiring.Choose("Backend", "broadcast.backend", "", []string{"redis"})
	})
}
