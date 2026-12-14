package llmclient_test

import (
	"encoding/json/jsontext"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/llm/llmclient"
)

func TestToolParametersTakeJSONTextAsWritten(t *testing.T) {
	t.Parallel()

	const text = `{"type":"object","properties":{"z":{"type":"string"},"a":{"type":"string"}}}`

	for name, params := range map[string]any{
		"bytes":    []byte(text),
		"string":   text,
		"jsontext": jsontext.Value(text),
	} {
		got, err := llmclient.Tool{Name: "t", Parameters: params}.ParametersJSON()
		require.NoError(t, err, name)
		assert.JSONEq(t, text, string(got), name)
	}

	got, err := llmclient.Tool{Name: "t", Parameters: map[string]any{"type": "object"}}.ParametersJSON()
	require.NoError(t, err)
	assert.JSONEq(t, `{"type":"object"}`, string(got))

	_, err = llmclient.Tool{Name: "t", Parameters: "{not json"}.ParametersJSON()
	require.ErrorIs(t, err, llmclient.ErrUnsupportedSetting)
}
