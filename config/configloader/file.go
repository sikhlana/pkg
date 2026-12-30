package configloader

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"syscall"

	"github.com/pelletier/go-toml/v2"
	"github.com/spf13/viper"
)

// lineNumber finds the line a parser's message names, as YAML's "yaml: line 2: ..." does. Only the digits are kept.
var lineNumber = regexp.MustCompile(`\bline (\d+)\b`)

// readFile reads the config file at filename into the loader's viper or, when filename is empty, the first file the
// search finds. An explicit filename is the only file read.
func (l *loader) readFile(filename string, searchPaths []string) error {
	if filename == "" {
		found, searched, err := l.search(searchPaths)
		if err != nil {
			return err
		}

		if found == "" {
			l.logger.Info("no config file found", slog.Any("searched", searched))

			return nil
		}

		filename = found
	}

	settings, err := readSettings(filename)
	if err != nil {
		return fmt.Errorf("reading config file %q: %w", filename, err)
	}

	l.logger.Info("loaded config file", slog.String("path", filename))

	return l.take(settings)
}

// search returns the path of the first config file among the candidates, trying each format viper can decode in turn,
// or an empty path when there's none. searched lists what it looked for, as one pattern per candidate. A file it can't
// check, such as one in a directory it can't read, fails the search rather than being skipped.
func (l *loader) search(searchPaths []string) (string, []string, error) {
	candidates := l.candidates(searchPaths)
	searched := make([]string, 0, len(candidates))

	for _, c := range candidates {
		searched = append(searched, filepath.Join(c.dir, c.base+".*"))

		for _, ext := range searchExts {
			path := filepath.Join(c.dir, c.base+"."+ext)

			info, err := os.Stat(path)

			switch {
			case errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR):
				continue
			case err != nil:
				return "", nil, fmt.Errorf("searching for config file: %w", err)
			case info.Mode().IsRegular():
				return path, searched, nil
			}
		}
	}

	return "", searched, nil
}

// configBase is the name, without its extension, of the config file the search looks for in a directory of its own.
const configBase = "config"

// candidate is a place the search looks for a config file: a directory and the file's name without its extension.
type candidate struct {
	dir  string
	base string
}

// candidates returns where the search looks, most specific first: config in each of searchPaths, .<name> in the
// working directory, then config in $HOME/.config/<name>, $HOME/.<name> and /etc/<name>. The two under $HOME are
// skipped when there's no home directory.
func (l *loader) candidates(searchPaths []string) []candidate {
	candidates := make([]candidate, 0, len(searchPaths)+4)

	for _, dir := range searchPaths {
		candidates = append(candidates, candidate{dir: dir, base: configBase})
	}

	candidates = append(candidates, candidate{dir: ".", base: "." + l.name})

	if home, err := os.UserHomeDir(); err == nil {
		candidates = append(candidates,
			candidate{dir: filepath.Join(home, ".config", l.name), base: configBase},
			candidate{dir: filepath.Join(home, "."+l.name), base: configBase},
		)
	}

	return append(candidates, candidate{dir: filepath.Join("/etc", l.name), base: configBase})
}

// searchExts are the extensions the search tries, in viper's order: those it supports and has a decoder for, so a file
// in a format it can't read, such as config.ini, never stops the search.
var searchExts = decodableExts()

// decodableExts returns viper's supported extensions that its codec registry can decode.
func decodableExts() []string {
	registry := viper.NewCodecRegistry()

	return slices.DeleteFunc(slices.Clone(viper.SupportedExts), func(ext string) bool {
		_, err := registry.Decoder(ext)

		return err != nil
	})
}

// take puts settings, the config file's, into the loader's viper without the keys they leave empty, which it keeps in
// l.empty. Viper takes a null key, such as a section whose children are all commented out, for a leaf that hides every
// key beneath it, so an env variable bound beneath it would be read but never decoded, and an empty map for nothing at
// all.
func (l *loader) take(settings map[string]any) error {
	l.empty = emptyKeys("", reflect.ValueOf(settings))

	file := viper.New()

	if err := file.MergeConfigMap(settings); err != nil {
		return fmt.Errorf("reading config file: %w", err)
	}

	// AllSettings leaves out the null keys and the empty maps.
	if err := l.v.MergeConfigMap(file.AllSettings()); err != nil {
		return fmt.Errorf("reading config file: %w", err)
	}

	return nil
}

// emptyKeys returns the keys at and beneath key, lowercased as viper has them, that hold nothing in v, a decoded file's
// value: null or an empty map. The root's key is empty, and never one of them.
func emptyKeys(key string, v reflect.Value) []string {
	if v.Kind() == reflect.Interface {
		v = v.Elem()
	}

	if key != "" && (!v.IsValid() || v.Kind() == reflect.Map && v.Len() == 0) {
		return []string{key}
	}

	if v.Kind() != reflect.Map {
		return nil
	}

	var keys []string

	for name, value := range v.Seq2() {
		// YAML allows names that aren't strings, such as 1, which viper reads by their text too.
		keys = append(keys, emptyKeys(joinKey(key, strings.ToLower(fmt.Sprint(name))), value)...)
	}

	return keys
}

// readSettings returns the settings in the config file at path, decoded by viper's decoder for its extension, so they
// include the keys the file leaves empty, which viper itself doesn't show. An extension viper doesn't know, and one it
// knows but has no decoder for, fail with ErrUnsupportedFormat, naming the extension as written. A parse failure fails
// with ErrMalformedFile, without the parser's message, which can quote the file's contents, but with the format and the
// position the parser reports. Any other failure, such as a missing file, is returned as it is.
func readSettings(path string) (map[string]any, error) {
	format := strings.TrimPrefix(filepath.Ext(path), ".")

	if !slices.Contains(searchExts, format) {
		return nil, unsupportedFormat(format)
	}

	decoder, err := viper.NewCodecRegistry().Decoder(format)
	if err != nil {
		return nil, unsupportedFormat(format)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	settings := map[string]any{}

	err = decoder.Decode(data, settings)
	if err == nil {
		return settings, nil
	}

	if at := position(data, err); at != "" {
		return nil, fmt.Errorf("%w: %s syntax error at %s", ErrMalformedFile, format, at)
	}

	return nil, fmt.Errorf("%w: %s syntax error", ErrMalformedFile, format)
}

// unsupportedFormat returns ErrUnsupportedFormat naming ext, a file's extension without its dot, or saying there's
// none.
func unsupportedFormat(ext string) error {
	if ext == "" {
		return fmt.Errorf("%w: no extension", ErrUnsupportedFormat)
	}

	return fmt.Errorf("%w: extension .%s", ErrUnsupportedFormat, ext)
}

// position returns where in data, a config file's contents, the parse failure err happened, as the parser reports it,
// or an empty string when it reports nothing usable.
func position(data []byte, err error) string {
	if decodeErr, ok := errors.AsType[*toml.DecodeError](err); ok {
		row, column := decodeErr.Position()

		return fmt.Sprintf("line %d, column %d", row, column)
	}

	if syntaxErr, ok := errors.AsType[*json.SyntaxError](err); ok {
		return offsetPosition(data[:syntaxErr.Offset])
	}

	if match := lineNumber.FindStringSubmatch(err.Error()); match != nil {
		return "line " + match[1]
	}

	return ""
}

// offsetPosition returns the line and column that follow before, a file's contents up to an offset.
func offsetPosition(before []byte) string {
	line := bytes.Count(before, []byte("\n")) + 1
	column := len(before) - bytes.LastIndexByte(before, '\n')

	return fmt.Sprintf("line %d, column %d", line, column)
}
