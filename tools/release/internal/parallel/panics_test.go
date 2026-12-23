package parallel_test

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/tools/release/internal/parallel"
)

func TestPanicsFindsEveryPanic(t *testing.T) {
	first := &parallel.PanicError{Value: "boom", Stack: []byte("goroutine 7\n")}
	second := &parallel.PanicError{Value: "bang", Stack: []byte("goroutine 9\n")}

	err := errors.Join(
		fmt.Errorf("checking logger: %w", first),
		errors.New("other"),
		fmt.Errorf("checking kernel: %w", errors.Join(second)),
	)

	assert.Equal(t, []*parallel.PanicError{first, second}, parallel.Panics(err))
}

func TestPanicsWithoutAPanic(t *testing.T) {
	assert.Empty(t, parallel.Panics(errors.New("other")))
	assert.Empty(t, parallel.Panics(nil))
}

func TestLogPanicsLogsEveryStack(t *testing.T) {
	var out bytes.Buffer

	logger := slog.New(slog.NewJSONHandler(&out, nil))

	err := errors.Join(
		fmt.Errorf("checking logger: %w", &parallel.PanicError{Value: "boom", Stack: []byte("goroutine 7\n")}),
		errors.New("other"),
		fmt.Errorf("checking kernel: %w", &parallel.PanicError{Value: "bang", Stack: []byte("goroutine 9\n")}),
	)
	parallel.LogPanics(t.Context(), logger, slog.LevelError, err)

	lines := bytes.Split(bytes.TrimSpace(out.Bytes()), []byte("\n"))
	require.Len(t, lines, 2)
	assert.Contains(t, string(lines[0]), `"level":"ERROR"`)
	assert.Contains(t, string(lines[0]), `"error":"panicked: boom"`)
	assert.Contains(t, string(lines[0]), `"stack":"goroutine 7\n"`)
	assert.Contains(t, string(lines[1]), `"stack":"goroutine 9\n"`)
}
