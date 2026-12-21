package schedule_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/schedule"
)

func TestConfigRefusesANegativeConcurrency(t *testing.T) {
	t.Parallel()

	cfg := struct {
		Schedule schedule.Config `mapstructure:"schedule"`
	}{schedule.Config{Concurrency: -1}}

	err := configvalidator.Validate(&cfg)

	require.Error(t, err)
	assert.ErrorContains(t, err, "schedule.concurrency")
}

func TestConfigAcceptsZeroConcurrency(t *testing.T) {
	t.Parallel()

	assert.NoError(t, configvalidator.Validate(&schedule.Config{}))
}
