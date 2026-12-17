package broadcast_test

import (
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/broadcast"
	"go.saifmahmud.name/pkg/config/configvalidator"
)

func TestConfigHoldsOnlyTheMode(t *testing.T) {
	t.Parallel()

	assert.Equal(t, []string{"mode"}, configKeys(reflect.TypeFor[broadcast.Config](), ""))

	cfg := broadcast.Config{}
	require.NoError(t, configvalidator.Validate(&cfg), "an unset mode is valid config: it resolves at startup")
}
