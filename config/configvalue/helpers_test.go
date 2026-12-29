package configvalue_test

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/config/configvalue"
)

// openValue opens v without a logger and returns its value.
func openValue[T any](t *testing.T, v configvalue.Value[T]) T {
	t.Helper()

	r, err := v.Open(configvalue.Options[T]{})
	require.NoError(t, err)

	return r.Get(t.Context())
}

// writeFile writes contents to name in dir and returns its path.
func writeFile(t *testing.T, dir, name, contents string) string {
	t.Helper()

	path := filepath.Join(dir, name)

	require.NoError(t, os.WriteFile(path, []byte(contents), 0o600))

	return path
}

// fileURI returns a Value backed by path, as an operator would give it.
func fileURI[T any](t *testing.T, path string) configvalue.Value[T] {
	t.Helper()

	var v configvalue.Value[T]

	require.NoError(t, v.UnmarshalText([]byte("file://"+path)))

	return v
}

// assertHidden asserts that neither formatting any of printed, whatever the verb, nor logging it shows the literal
// hunter2, as text or as bytes.
func assertHidden(t *testing.T, printed ...any) {
	t.Helper()

	// The literal as text, and the start of its bytes as each verb prints them.
	leaks := []string{"hunter2", "104 117 110", "0x68, 0x75, 0x6e", "68756e", "68 75 6e", "150 165 156"}

	for _, v := range printed {
		for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%d", "%x", "% x", "%o", "%t", "%g", "%p"} {
			out := fmt.Sprintf(verb, v)

			for _, leak := range leaks {
				assert.NotContains(t, out, leak, "%s of %T", verb, v)
			}
		}

		var buf bytes.Buffer

		slog.New(slog.NewTextHandler(&buf, nil)).Info("started", slog.Any("value", v))

		for _, leak := range leaks {
			assert.NotContains(t, buf.String(), leak, "a record of %T", v)
		}
	}
}

// recorder is a slog.Handler that keeps every record it's handed.
type recorder struct {
	mu      sync.Mutex
	records []slog.Record
}

func (*recorder) Enabled(context.Context, slog.Level) bool { return true }

func (r *recorder) Handle(_ context.Context, rec slog.Record) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.records = append(r.records, rec.Clone())

	return nil
}

func (r *recorder) WithAttrs([]slog.Attr) slog.Handler { return r }
func (r *recorder) WithGroup(string) slog.Handler      { return r }

// at returns each record at level, as render renders it.
func (r *recorder) at(level slog.Level) []string {
	r.mu.Lock()
	defer r.mu.Unlock()

	var out []string

	for _, rec := range r.records {
		if rec.Level == level {
			out = append(out, render(rec))
		}
	}

	return out
}

// all returns every record, as render renders it, joined by newlines.
func (r *recorder) all() string {
	r.mu.Lock()
	defer r.mu.Unlock()

	lines := make([]string, 0, len(r.records))

	for _, rec := range r.records {
		lines = append(lines, render(rec))
	}

	return strings.Join(lines, "\n")
}

// render returns a record as its message followed by its attributes, one key=value each.
func render(rec slog.Record) string {
	text := rec.Message

	rec.Attrs(func(a slog.Attr) bool {
		text += " " + a.String()

		return true
	})

	return text
}
