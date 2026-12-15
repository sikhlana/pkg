package grpcserver_test

import (
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/config/configloader"
	"go.saifmahmud.name/pkg/config/configvalidator"
	"go.saifmahmud.name/pkg/grpc/grpcserver"
	"go.saifmahmud.name/pkg/http/httpserver"
)

func TestConfigRejectsNegativeLimits(t *testing.T) {
	t.Parallel()

	cfg := plain()
	cfg.MaxMessageBytes = -1
	cfg.MaxCallDuration = -time.Second

	err := configvalidator.Validate(&cfg)

	assert.Equal(t, map[string]error{
		"max_message_bytes": &configvalidator.RuleError{Tag: "gte", Param: "0"},
		"max_call_duration": &configvalidator.RuleError{Tag: "gte", Param: "0"},
	}, byKey(t, err))
}

func TestConfigReportsServerProblemsAsHTTPServerDoes(t *testing.T) {
	t.Parallel()

	cfg := plain()
	cfg.ReadTimeout = -1
	cfg.ShutdownTimeout = -1

	err := configvalidator.Validate(&cfg)
	require.ErrorIs(t, err, httpserver.ErrNegativeTimeout)

	server := cfg.Config
	alone := byKey(t, configvalidator.Validate(&server))

	assert.Equal(t, map[string]error{
		"read_timeout":     httpserver.ErrNegativeTimeout,
		"shutdown_timeout": httpserver.ErrNegativeTimeout,
	}, alone)
	assert.Equal(t, alone, byKey(t, err), "reported as httpserver reports them")
}

func TestConfigZeroLimitsAreValid(t *testing.T) {
	t.Parallel()

	cfg := plain()

	require.NoError(t, configvalidator.Validate(&cfg))
}

// app is an application config holding one gRPC server's section, as configloader loads it.
type app struct {
	GRPC grpcserver.Config `mapstructure:"grpc"`
}

// load loads an app from a YAML file holding contents.
func load(t *testing.T, contents string) (app, error) {
	t.Helper()

	file := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(file, []byte(contents), 0o600))

	return configloader.Load(configloader.Options[app]{
		Name:     "grpcservertest",
		Filename: file,
		Logger:   slog.New(slog.DiscardHandler),
	})
}

func TestConfigLoadsOneSectionForAServer(t *testing.T) {
	t.Parallel()

	cfg, err := load(t, `
grpc:
  host: 127.0.0.1
  port: 8081
  shutdown_timeout: 30s
  max_message_bytes: 1024
  max_call_duration: 1m
  reflection: true
`)
	require.NoError(t, err)

	assert.Equal(t, grpcserver.Config{
		Host: "127.0.0.1", Port: 8081, ShutdownTimeout: 30 * time.Second,
		MaxMessageBytes: 1024,
		MaxCallDuration: time.Minute,
		Reflection:      true,
	}, cfg.GRPC)
}

func TestConfigLoadFailsUnderTheKey(t *testing.T) {
	t.Parallel()

	_, err := load(t, "grpc:\n  max_message_bytes: -1\n")

	assert.Equal(t, map[string]error{
		"grpc.max_message_bytes": &configvalidator.RuleError{Tag: "gte", Param: "0"},
	}, byKey(t, err))
}

// byKey returns each violation in err under its key: the sentinel it matches, or its own error when it matches none.
func byKey(t *testing.T, err error) map[string]error {
	t.Helper()

	violations, ok := errors.AsType[configvalidator.Errors](err)
	require.True(t, ok, "not a configvalidator.Errors: %v", err)

	got := make(map[string]error)

	for _, v := range violations {
		e, isError := errors.AsType[*configvalidator.Error](v)
		require.True(t, isError, "not a *configvalidator.Error: %v", v)

		got[e.Key] = e.Err

		if errors.Is(e.Err, httpserver.ErrNegativeTimeout) {
			got[e.Key] = httpserver.ErrNegativeTimeout
		}
	}

	return got
}
