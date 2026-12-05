package httppagination_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/http/httppagination"
)

func TestConfigRequiresKeys(t *testing.T) {
	field, rule, _ := failure(t, validate(&httppagination.Config{}))

	assert.Equal(t, "keys", field)
	assert.Equal(t, "required", rule)
}

func TestConfigRequiresAtLeastOneKey(t *testing.T) {
	field, rule, param := failure(t, validate(&httppagination.Config{Keys: []configvalue.Bytes{}}))

	assert.Equal(t, "keys", field)
	assert.Equal(t, "min", rule)
	assert.Equal(t, "1", param)
}

func TestConfigWithKeyIsValid(t *testing.T) {
	assert.NoError(t, validate(&httppagination.Config{Keys: literals(key("a"))}))
}
