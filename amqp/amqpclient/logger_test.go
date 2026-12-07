package amqpclient_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/amqp/amqpclient"
)

// records decodes the JSON records in buf, one per line.
func records(t *testing.T, buf *syncBuffer) []map[string]any {
	t.Helper()

	var got []map[string]any

	for line := range strings.SplitSeq(strings.TrimSpace(buf.String()), "\n") {
		var rec map[string]any

		require.NoError(t, json.Unmarshal([]byte(line), &rec))

		got = append(got, rec)
	}

	return got
}

func TestLibraryLoggerRecordShape(t *testing.T) {
	t.Parallel()

	var buf syncBuffer

	logger := slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	l := amqpclient.NewLibraryLogger(logger.With(slog.String("client", "orders")))

	l.Fatalf("fatal %d", 1)
	l.Errorf("error %d", 2)
	l.Warnf("warn %d", 3)
	l.Infof("info %d", 4)
	l.Debugf("debug %d", 5)

	got := records(t, &buf)
	require.Len(t, got, 5, "Fatalf returns rather than exiting")

	want := []struct{ level, text string }{
		{"ERROR", "fatal 1"},
		{"ERROR", "error 2"},
		{"WARN", "warn 3"},
		{"DEBUG", "info 4"},
		{"DEBUG", "debug 5"},
	}

	for i, w := range want {
		assert.Equal(t, w.level, got[i]["level"])
		assert.Equal(t, "amqp client", got[i]["msg"])
		assert.Equal(t, w.text, got[i]["text"])
		assert.Equal(t, "orders", got[i]["client"])
	}
}

func TestLibraryLoggerMasksURLArguments(t *testing.T) {
	t.Parallel()

	var buf syncBuffer

	l := amqpclient.NewLibraryLogger(slog.New(slog.NewJSONHandler(&buf, nil)))

	l.Warnf(
		"failed to connect to amqp server %s: %v",
		"amqp://orders:hunter2@broker.internal:5672",
		errors.New("refused"),
	)
	l.Warnf("plain %s and %s", "broker.internal:5672", "amqp://broker.internal:5672/")

	got := records(t, &buf)
	require.Len(t, got, 2)

	assert.NotContains(t, buf.String(), "hunter2")
	assert.Contains(t, got[0]["text"], "orders")
	assert.Contains(t, got[0]["text"], "broker.internal:5672")
	assert.Contains(t, got[0]["text"], ": refused")
	assert.Equal(t, "plain broker.internal:5672 and amqp://broker.internal:5672/", got[1]["text"],
		"strings without user info are left as they are")
}

func TestLibraryLoggerSkipsDisabledLevels(t *testing.T) {
	t.Parallel()

	var buf syncBuffer

	l := amqpclient.NewLibraryLogger(slog.New(slog.NewJSONHandler(&buf, nil)))

	l.Infof("waiting %s", "5s")
	l.Debugf("debug")

	assert.Empty(t, buf.String())
}

func TestLibraryLoggerMasksURLsInErrorArguments(t *testing.T) {
	t.Parallel()

	var buf syncBuffer

	l := amqpclient.NewLibraryLogger(slog.New(slog.NewJSONHandler(&buf, nil)))
	parseErr := &url.Error{
		Op:  "parse",
		URL: "amqp://orders:s3cret@[127.0.0.1]:5672",
		Err: errors.New("invalid IP-literal"),
	}

	l.Warnf("failed to connect: %v", parseErr)
	l.Errorf(
		"error reconnecting: %v",
		errors.Join(errors.New("dial tcp: refused"), fmt.Errorf("dialling: %w", parseErr)),
	)
	l.Errorf("plain: %v", errors.New("dial tcp 127.0.0.1:5672: connect: connection refused"))

	got := records(t, &buf)
	require.Len(t, got, 3)

	assert.NotContains(t, buf.String(), "s3cret")
	assert.Contains(t, got[0]["text"], "invalid IP-literal")
	assert.Contains(t, got[1]["text"], "dial tcp: refused")
	assert.Contains(t, got[1]["text"], "invalid IP-literal")
	assert.Equal(t, "plain: dial tcp 127.0.0.1:5672: connect: connection refused", got[2]["text"])
}
