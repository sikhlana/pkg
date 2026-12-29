package configvalue_test

import (
	"errors"
	"io/fs"
	"log/slog"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/config/configvalue"
)

var errMismatch = errors.New("halves don't match")

// parsePair stands in for a key pair parser: its two sources must hold the same text, which is the value.
func parsePair(contents [][]byte) (string, error) {
	if string(contents[0]) != string(contents[1]) {
		return "", errMismatch
	}

	return string(contents[0]), nil
}

// pairFiles writes a "cert" and a "key" file holding contents and returns them as sources.
func pairFiles(t *testing.T, dir, contents string) (configvalue.File[[]byte], configvalue.File[[]byte]) {
	t.Helper()

	return configvalue.FromPath[[]byte](writeFile(t, dir, "cert", contents)),
		configvalue.FromPath[[]byte](writeFile(t, dir, "key", contents))
}

func TestOpenMissingFile(t *testing.T) {
	dir := t.TempDir()
	cert := configvalue.FromPath[[]byte](writeFile(t, dir, "cert", "a"))
	key := configvalue.FromPath[[]byte](filepath.Join(dir, "key"))

	_, err := configvalue.Open(parsePair, configvalue.Options[string]{}, cert, key)

	require.ErrorIs(t, err, fs.ErrNotExist)
	assert.Contains(t, err.Error(), "opening "+cert.Path()+", "+key.Path()+": ")
}

func TestOpenOversizedFile(t *testing.T) {
	dir := t.TempDir()
	path := writeFile(t, dir, "big", strings.Repeat("x", 1<<20+1))

	_, err := fileURI[string](t, path).Open(configvalue.Options[string]{})

	require.ErrorIs(t, err, configvalue.ErrFileTooLarge)
	assert.Contains(t, err.Error(), path)
}

func TestOpenFileAtLimit(t *testing.T) {
	path := writeFile(t, t.TempDir(), "big", strings.Repeat("x", 1<<20))

	r, err := fileURI[[]byte](t, path).Open(configvalue.Options[[]byte]{})
	require.NoError(t, err)

	assert.Len(t, r.Get(t.Context()), 1<<20)
}

func TestOpenContentsThatDontParse(t *testing.T) {
	dir := t.TempDir()
	cert := configvalue.FromPath[[]byte](writeFile(t, dir, "cert", "a"))
	key := configvalue.FromPath[[]byte](writeFile(t, dir, "key", "b"))

	_, err := configvalue.Open(parsePair, configvalue.Options[string]{}, cert, key)

	require.ErrorIs(t, err, errMismatch)
	assert.Contains(t, err.Error(), cert.Path())
	assert.Contains(t, err.Error(), key.Path())
}

func TestOpenUnset(t *testing.T) {
	cert := configvalue.FromPath[[]byte](writeFile(t, t.TempDir(), "cert", "a"))

	_, err := configvalue.Open(parsePair, configvalue.Options[string]{}, cert, configvalue.Value[[]byte]{})

	require.ErrorIs(t, err, configvalue.ErrUnset)
	assert.Contains(t, err.Error(), cert.Path())

	_, err = configvalue.String{}.Open(configvalue.Options[string]{})

	require.ErrorIs(t, err, configvalue.ErrUnset)

	_, err = configvalue.File[string]{}.Open(configvalue.Options[string]{})

	require.ErrorIs(t, err, configvalue.ErrUnset)
}

func TestOpenLiteralsOnly(t *testing.T) {
	cert := configvalue.Literal([]byte("cert-literal"))

	var key configvalue.Value[[]byte]

	require.NoError(t, key.UnmarshalText([]byte("key-literal")))

	_, err := configvalue.Open(parsePair, configvalue.Options[string]{}, cert, key)

	require.ErrorIs(t, err, errMismatch)
	assert.Equal(t, errMismatch.Error(), err.Error())
	assert.NotContains(t, err.Error(), "literal")
}

func TestOpenLiteralBytes(t *testing.T) {
	var decoded configvalue.Value[netip.Prefix]

	require.NoError(t, decoded.UnmarshalText([]byte("10.0.0.0/8")))

	sources := []configvalue.Source{
		configvalue.Literal([]byte("x")),
		configvalue.Literal("x"),
		configvalue.Literal(netip.MustParsePrefix("10.0.0.0/8")),
		decoded,
		configvalue.Literal(-42),
		configvalue.Literal(0.25),
	}

	want := []string{"x", "x", "10.0.0.0/8", "10.0.0.0/8", "-42", "0.25"}

	for i, s := range sources {
		r, err := configvalue.Open(func(c [][]byte) (string, error) { return string(c[0]), nil },
			configvalue.Options[string]{}, s)
		require.NoError(t, err)

		assert.Equal(t, want[i], r.Get(t.Context()))
	}
}

// opened keeps an opened value in an unexported field, where fmt calls none of its methods.
type opened struct {
	count *configvalue.Reloader[int]
}

func TestReloaderNeverPrintsALiteralSource(t *testing.T) {
	var decoded configvalue.String

	require.NoError(t, decoded.UnmarshalText([]byte("hunter2")))

	r, err := configvalue.Open(func(contents [][]byte) (int, error) { return len(contents), nil },
		configvalue.Options[int]{}, decoded, configvalue.Literal("hunter2"), configvalue.Literal([]byte("hunter2")))
	require.NoError(t, err)

	single, err := decoded.Open(configvalue.Options[string]{})
	require.NoError(t, err)

	assertHidden(t, r, single, opened{count: r}, &opened{count: r})
	assert.Equal(t, 3, r.Get(t.Context()))
}

func TestOpenUnsupportedLiteralSource(t *testing.T) {
	type opaque struct{ A int }

	_, err := configvalue.Open(func([][]byte) (string, error) { return "", nil },
		configvalue.Options[string]{}, configvalue.Literal(opaque{A: 1}))

	require.ErrorIs(t, err, configvalue.ErrUnsupportedType)
	assert.Contains(t, err.Error(), "configvalue_test.opaque")
}

func TestOpenUnsupportedLiteralValue(t *testing.T) {
	type opaque struct{ A int }

	r, err := configvalue.Literal(opaque{A: 1}).Open(configvalue.Options[opaque]{})
	require.NoError(t, err)

	assert.Equal(t, opaque{A: 1}, r.Get(t.Context()))
}

func TestOpenDecodesByType(t *testing.T) {
	dir := t.TempDir()

	t.Run("string with a trailing newline", func(t *testing.T) {
		path := writeFile(t, dir, "s1", "s3cret\n")

		assert.Equal(t, "s3cret", openValue(t, fileURI[string](t, path)))
	})

	t.Run("other whitespace", func(t *testing.T) {
		path := writeFile(t, dir, "s2", " pass word \r\n")

		assert.Equal(t, " pass word ", openValue(t, fileURI[string](t, path)))
	})

	t.Run("bytes", func(t *testing.T) {
		path := writeFile(t, dir, "b", "key\n")

		assert.Equal(t, []byte("key\n"), openValue(t, fileURI[[]byte](t, path)))
	})

	t.Run("text-decoded", func(t *testing.T) {
		path := writeFile(t, dir, "p", "10.0.0.0/8\r\n")

		assert.Equal(t, netip.MustParsePrefix("10.0.0.0/8"), openValue(t, fileURI[netip.Prefix](t, path)))
	})

	t.Run("int and float", func(t *testing.T) {
		assert.Equal(t, 8080, openValue(t, fileURI[int](t, writeFile(t, dir, "i", "8080\n"))))
		assert.InDelta(t, 0.5, openValue(t, fileURI[float64](t, writeFile(t, dir, "f", "0.5\r\n"))), 0)
	})

	t.Run("bad int contents", func(t *testing.T) {
		path := writeFile(t, dir, "bad", "hunter2\n")

		_, err := fileURI[int](t, path).Open(configvalue.Options[int]{})

		require.ErrorIs(t, err, configvalue.ErrInvalidValue)
		assert.Contains(t, err.Error(), path)
		assert.NotContains(t, err.Error(), "hunter2")
	})

	t.Run("literal kept as it is", func(t *testing.T) {
		var v configvalue.String

		require.NoError(t, v.UnmarshalText([]byte("s3cret\n")))

		assert.Equal(t, "s3cret\n", openValue(t, v))
	})

	t.Run("unsupported file-backed type", func(t *testing.T) {
		path := writeFile(t, dir, "u", "x")

		_, err := configvalue.FromPath[struct{ A int }](path).Open(configvalue.Options[struct{ A int }]{})

		require.ErrorIs(t, err, configvalue.ErrUnsupportedType)
		assert.Contains(t, err.Error(), path)
	})
}

func TestFileOpenRelativePath(t *testing.T) {
	dir := t.TempDir()

	require.NoError(t, os.Mkdir(filepath.Join(dir, "certs"), 0o700))
	writeFile(t, dir, filepath.Join("certs", "tls.crt"), "cert")
	t.Chdir(dir)

	r, err := configvalue.FromPath[string]("certs/tls.crt").Open(configvalue.Options[string]{})
	require.NoError(t, err)

	assert.Equal(t, "cert", r.Get(t.Context()))
}

func TestOpenNegativeInterval(t *testing.T) {
	path := writeFile(t, t.TempDir(), "s", "x")

	_, err := fileURI[string](t, path).Open(configvalue.Options[string]{Interval: -time.Second})

	require.ErrorIs(t, err, configvalue.ErrNegativeInterval)

	_, err = configvalue.Literal("x").Open(configvalue.Options[string]{Interval: -time.Second})

	require.ErrorIs(t, err, configvalue.ErrNegativeInterval)
}

func TestReloaderRefresh(t *testing.T) {
	t.Run("changed file after the interval", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			path := writeFile(t, t.TempDir(), "s", "old")

			r, err := fileURI[string](t, path).Open(configvalue.Options[string]{})
			require.NoError(t, err)

			writeFile(t, filepath.Dir(path), "s", "new")
			time.Sleep(29 * time.Second)

			assert.Equal(t, "old", r.Get(t.Context()))

			time.Sleep(time.Second)

			assert.Equal(t, "new", r.Get(t.Context()))
		})
	})

	t.Run("interval set when opening", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			path := writeFile(t, t.TempDir(), "s", "old")

			r, err := fileURI[string](t, path).Open(configvalue.Options[string]{Interval: 10 * time.Second})
			require.NoError(t, err)

			writeFile(t, filepath.Dir(path), "s", "new")
			time.Sleep(10 * time.Second)

			assert.Equal(t, "new", r.Get(t.Context()))
		})
	})

	t.Run("symlink swap", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			dir := t.TempDir()
			a := writeFile(t, dir, "a", "old")
			b := writeFile(t, dir, "b", "new")
			link := filepath.Join(dir, "link")

			mtime := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)

			require.NoError(t, os.Chtimes(a, mtime, mtime))
			require.NoError(t, os.Chtimes(b, mtime, mtime))
			require.NoError(t, os.Symlink(a, link))

			r, err := fileURI[string](t, link).Open(configvalue.Options[string]{})
			require.NoError(t, err)

			require.NoError(t, os.Symlink(b, link+".tmp"))
			require.NoError(t, os.Rename(link+".tmp", link))
			time.Sleep(30 * time.Second)

			assert.Equal(t, "new", r.Get(t.Context()))
		})
	})

	t.Run("literal never changes", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var rec recorder

			r, err := configvalue.Literal("hunter2").Open(configvalue.Options[string]{Logger: slog.New(&rec)})
			require.NoError(t, err)

			time.Sleep(time.Hour)

			assert.Equal(t, "hunter2", r.Get(t.Context()))
			assert.Len(t, rec.at(slog.LevelInfo), 1)
			assert.Empty(t, rec.at(slog.LevelWarn))
			assert.NotContains(t, rec.all(), "hunter2")
		})
	})
}

func TestReloaderConcurrentReads(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		path := writeFile(t, dir, "s", "old")

		var parses atomic.Int32

		release := make(chan struct{})
		parse := func(c [][]byte) (string, error) {
			if parses.Add(1) > 1 {
				<-release
			}

			return string(c[0]), nil
		}

		r, err := configvalue.Open(parse, configvalue.Options[string]{}, configvalue.FromPath[string](path))
		require.NoError(t, err)

		writeFile(t, dir, "s", "new")
		time.Sleep(30 * time.Second)

		// The first reader takes the check and blocks in parse; the rest must return the old value without waiting.
		go r.Get(t.Context())

		synctest.Wait()

		var wg sync.WaitGroup

		got := make([]string, 50)

		for i := range got {
			wg.Go(func() { got[i] = r.Get(t.Context()) })
		}

		synctest.Wait()

		close(release)
		wg.Wait()
		synctest.Wait()

		for _, v := range got {
			assert.Equal(t, "old", v)
		}

		assert.Equal(t, int32(2), parses.Load())
		assert.Equal(t, "new", r.Get(t.Context()))
		assert.Equal(t, int32(2), parses.Load())
	})
}

func TestReloaderKeepsLastGood(t *testing.T) {
	t.Run("file removed", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			path := writeFile(t, t.TempDir(), "s", "old")

			r, err := fileURI[string](t, path).Open(configvalue.Options[string]{})
			require.NoError(t, err)

			require.NoError(t, os.Remove(path))
			time.Sleep(30 * time.Second)

			assert.Equal(t, "old", r.Get(t.Context()))
		})
	})

	t.Run("oversized file", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			path := writeFile(t, t.TempDir(), "s", "old")

			r, err := fileURI[string](t, path).Open(configvalue.Options[string]{})
			require.NoError(t, err)

			writeFile(t, filepath.Dir(path), "s", strings.Repeat("x", 1<<20+1))
			time.Sleep(30 * time.Second)

			assert.Equal(t, "old", r.Get(t.Context()))
		})
	})

	t.Run("contents rejected by the check", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			dir := t.TempDir()
			path := writeFile(t, dir, "s", "old")
			check := func(v string) error {
				if v == "bad" {
					return errMismatch
				}

				return nil
			}

			r, err := fileURI[string](t, path).Open(configvalue.Options[string]{Check: check})
			require.NoError(t, err)

			writeFile(t, dir, "s", "bad")
			time.Sleep(30 * time.Second)

			assert.Equal(t, "old", r.Get(t.Context()))

			writeFile(t, dir, "s", "good")
			time.Sleep(30 * time.Second)

			assert.Equal(t, "good", r.Get(t.Context()))
		})
	})

	t.Run("check never applied to opening", func(t *testing.T) {
		path := writeFile(t, t.TempDir(), "s", "bad")

		r, err := fileURI[string](t, path).Open(configvalue.Options[string]{
			Check: func(string) error { return errMismatch },
		})
		require.NoError(t, err)

		assert.Equal(t, "bad", r.Get(t.Context()))
	})
}

func TestReloaderSeveralAsOne(t *testing.T) {
	t.Run("certificate written before its key", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			dir := t.TempDir()
			cert, key := pairFiles(t, dir, "one")

			r, err := configvalue.Open(parsePair, configvalue.Options[string]{}, cert, key)
			require.NoError(t, err)

			writeFile(t, dir, "cert", "two")
			time.Sleep(30 * time.Second)

			assert.Equal(t, "one", r.Get(t.Context()))

			writeFile(t, dir, "key", "two")
			time.Sleep(30 * time.Second)

			assert.Equal(t, "two", r.Get(t.Context()))
		})
	})

	t.Run("literal beside a file", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			dir := t.TempDir()
			key := configvalue.FromPath[[]byte](writeFile(t, dir, "key", "one"))

			r, err := configvalue.Open(
				parsePair,
				configvalue.Options[string]{},
				configvalue.Literal([]byte("one")),
				key,
			)
			require.NoError(t, err)

			writeFile(t, dir, "key", "two")
			time.Sleep(30 * time.Second)

			assert.Equal(t, "one", r.Get(t.Context()))
		})
	})
}

func TestReloaderLogging(t *testing.T) {
	t.Run("opened", func(t *testing.T) {
		var rec recorder

		path := writeFile(t, t.TempDir(), "s", "s3cret")

		_, err := fileURI[string](
			t,
			path,
		).Open(configvalue.Options[string]{Name: "db password", Logger: slog.New(&rec)})
		require.NoError(t, err)

		infos := rec.at(slog.LevelInfo)

		require.Len(t, infos, 1)
		assert.Contains(t, infos[0], "db password loaded")
		assert.Contains(t, infos[0], path)
		assert.NotContains(t, rec.all(), "s3cret")
	})

	t.Run("default name", func(t *testing.T) {
		var rec recorder

		_, err := configvalue.Literal("x").Open(configvalue.Options[string]{Logger: slog.New(&rec)})
		require.NoError(t, err)

		assert.Equal(t, []string{"config value loaded"}, rec.at(slog.LevelInfo))
	})

	t.Run("attributes from the module", func(t *testing.T) {
		var rec recorder

		path := writeFile(t, t.TempDir(), "s", "s3cret")

		_, err := configvalue.FromPath[string](path).Open(configvalue.Options[string]{
			Attrs:  []slog.Attr{slog.String("cert_file", path)},
			Logger: slog.New(&rec),
		})
		require.NoError(t, err)

		infos := rec.at(slog.LevelInfo)

		require.Len(t, infos, 1)
		assert.Contains(t, infos[0], "cert_file="+path)
	})

	t.Run("swapped in", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var rec recorder

			path := writeFile(t, t.TempDir(), "s", "old")

			r, err := fileURI[string](t, path).Open(configvalue.Options[string]{
				Logger:   slog.New(&rec),
				Describe: func(v string) []slog.Attr { return []slog.Attr{slog.Int("length", len(v))} },
			})
			require.NoError(t, err)

			writeFile(t, filepath.Dir(path), "s", "newer")
			time.Sleep(30 * time.Second)
			r.Get(t.Context())

			infos := rec.at(slog.LevelInfo)

			require.Len(t, infos, 2)
			assert.Contains(t, infos[1], "config value reloaded")
			assert.Contains(t, infos[1], path)
			assert.Contains(t, infos[1], "length=5")
			assert.NotContains(t, rec.all(), "newer")
		})
	})

	t.Run("no logger", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			path := writeFile(t, t.TempDir(), "s", "old")

			r, err := fileURI[string](t, path).Open(configvalue.Options[string]{})
			require.NoError(t, err)

			require.NoError(t, os.Remove(path))
			time.Sleep(30 * time.Second)
			r.Get(t.Context())

			writeFile(t, filepath.Dir(path), "s", "new")
			time.Sleep(30 * time.Second)

			assert.Equal(t, "new", r.Get(t.Context()))
		})
	})
}

func TestReloaderFailuresReportedOncePerChange(t *testing.T) {
	t.Run("contents that keep failing", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var rec recorder

			dir := t.TempDir()
			cert, key := pairFiles(t, dir, "one")

			r, err := configvalue.Open(parsePair, configvalue.Options[string]{Logger: slog.New(&rec)}, cert, key)
			require.NoError(t, err)

			writeFile(t, dir, "cert", "two")

			for range 3 {
				time.Sleep(30 * time.Second)
				r.Get(t.Context())
			}

			warns := rec.at(slog.LevelWarn)

			require.Len(t, warns, 1)
			assert.Contains(t, warns[0], "parsing config value failed, keeping the last good one")
			assert.Contains(t, warns[0], cert.Path())
		})
	})

	t.Run("file that stays missing", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var rec recorder

			path := writeFile(t, t.TempDir(), "s", "old")

			r, err := fileURI[string](t, path).Open(configvalue.Options[string]{Logger: slog.New(&rec)})
			require.NoError(t, err)

			require.NoError(t, os.Remove(path))

			for range 3 {
				time.Sleep(30 * time.Second)
				r.Get(t.Context())
			}

			warns := rec.at(slog.LevelWarn)

			require.Len(t, warns, 3)

			for _, w := range warns {
				assert.Contains(t, w, "reading config value failed, keeping the last good one")
				assert.Contains(t, w, path)
			}
		})
	})
}

func TestNoContentsInErrorsOrRecords(t *testing.T) {
	const marker = "MARKER-7f3c"

	t.Run("opening", func(t *testing.T) {
		path := writeFile(t, t.TempDir(), "p", marker+"\n")

		_, err := fileURI[netip.Prefix](t, path).Open(configvalue.Options[netip.Prefix]{})

		require.ErrorIs(t, err, configvalue.ErrInvalidValue)
		assert.Contains(t, err.Error(), path)
		assert.NotContains(t, err.Error(), marker)
	})

	t.Run("refreshing", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var rec recorder

			path := writeFile(t, t.TempDir(), "p", "10.0.0.0/8")

			r, err := fileURI[netip.Prefix](t, path).Open(configvalue.Options[netip.Prefix]{Logger: slog.New(&rec)})
			require.NoError(t, err)

			writeFile(t, filepath.Dir(path), "p", marker)
			time.Sleep(30 * time.Second)

			assert.Equal(t, netip.MustParsePrefix("10.0.0.0/8"), r.Get(t.Context()))

			warns := rec.at(slog.LevelWarn)

			require.Len(t, warns, 1)
			assert.Contains(t, warns[0], path)
			assert.NotContains(t, rec.all(), marker)
		})
	})
}
