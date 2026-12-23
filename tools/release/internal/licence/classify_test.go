package licence_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/tools/release/internal/licence"
)

// The texts in testdata come from github.com/google/licensecheck v0.3.1's testdata, minus its header lines.

func TestClassifyAccepted(t *testing.T) {
	for _, id := range []string{
		"MIT", "BSD-2-Clause", "BSD-3-Clause", "0BSD", "ISC", "Apache-2.0", "MPL-2.0", "Zlib", "Unlicense", "CC0-1.0",
	} {
		t.Run(id, func(t *testing.T) {
			v, err := licence.Classify(moduleDir(t, map[string]string{"LICENSE": text(t, id)}))
			require.NoError(t, err)

			assert.Equal(t, licence.Verdict{Kind: licence.Accepted, Licences: []string{id}}, v)
		})
	}
}

func TestClassifyNotAccepted(t *testing.T) {
	for _, id := range []string{
		"GPL-3.0", "LGPL-2.1", "AGPL-3.0", "SSPL-1.0", "CommonsClause", "PolyForm-Noncommercial-1.0.0",
	} {
		t.Run(id, func(t *testing.T) {
			v, err := licence.Classify(moduleDir(t, map[string]string{"LICENSE": text(t, id)}))
			require.NoError(t, err)

			assert.Equal(t, licence.Verdict{Kind: licence.NotAccepted, Licences: []string{id}}, v)
		})
	}
}

// An accepted licence beside one that isn't, such as a vendored component's, fails the module.
func TestClassifyAnyUnacceptedMatchFails(t *testing.T) {
	v, err := licence.Classify(moduleDir(t, map[string]string{
		"LICENSE":     text(t, "MIT"),
		"COPYING.txt": text(t, "GPL-3.0"),
	}))
	require.NoError(t, err)

	assert.Equal(t, licence.Verdict{Kind: licence.NotAccepted, Licences: []string{"GPL-3.0"}}, v)
}

func TestClassifyWithoutALicenceFile(t *testing.T) {
	v, err := licence.Classify(moduleDir(t, map[string]string{"README.md": "# lib\n"}))
	require.NoError(t, err)

	assert.Equal(t, licence.Verdict{Kind: licence.Unrecognised}, v)
}

// license.go starts with a licence file's name but is Go source: a GPL text in it is no licence file.
func TestClassifyIgnoresGoSourceNamedLikeALicence(t *testing.T) {
	v, err := licence.Classify(moduleDir(t, map[string]string{
		"LICENSE":    text(t, "MIT"),
		"license.go": "package lib\n\nconst gpl = `" + text(t, "GPL-3.0") + "`\n",
	}))
	require.NoError(t, err)

	assert.Equal(t, licence.Verdict{Kind: licence.Accepted, Licences: []string{"MIT"}}, v)
}

// A second licence file nothing recognises, such as commercial terms beside an MIT LICENSE, fails the module.
func TestClassifyAnUnrecognisedFileBesideAnAcceptedOne(t *testing.T) {
	v, err := licence.Classify(moduleDir(t, map[string]string{
		"LICENSE": text(t, "MIT"),
		"LICENSE.code": "Commercial licence. You may not use, copy or distribute this software without a paid " +
			"subscription from the vendor, and every copy must be destroyed when the subscription ends.\n",
	}))
	require.NoError(t, err)

	assert.Equal(t, licence.Verdict{Kind: licence.Unrecognised, Unrecognised: []string{"LICENSE.code"}}, v)
}

func TestClassifyBelowTheCoverageThreshold(t *testing.T) {
	filler := strings.Repeat("This paragraph is not part of any licence and says nothing in particular. ", 60)

	v, err := licence.Classify(moduleDir(t, map[string]string{"LICENSE": text(t, "MIT") + "\n" + filler}))
	require.NoError(t, err)

	assert.Equal(t, licence.Verdict{Kind: licence.Unrecognised, Unrecognised: []string{"LICENSE"}}, v)
}

// The Unlicense ships as UNLICENSE, as github.com/elnormous/contenttype's does.
func TestClassifyFindsAnUnlicenseFile(t *testing.T) {
	for _, name := range []string{"UNLICENSE", "unlicence"} {
		t.Run(name, func(t *testing.T) {
			v, err := licence.Classify(moduleDir(t, map[string]string{name: text(t, "Unlicense")}))
			require.NoError(t, err)

			assert.Equal(t, licence.Verdict{Kind: licence.Accepted, Licences: []string{"Unlicense"}}, v)
		})
	}
}

func TestClassifyFindsEveryLicenceFileName(t *testing.T) {
	for _, name := range []string{
		"LICENSE", "LICENCE.md", "copying", "License.txt", "COPYING", "LICENSE-APACHE-2.0.txt", "LICENSE-MIT",
		"MIT-LICENSE", "mit_licence", "COPYING.LESSER.markdown", "LICENSE.rst",
	} {
		t.Run(name, func(t *testing.T) {
			v, err := licence.Classify(moduleDir(t, map[string]string{name: text(t, "BSD-3-Clause")}))
			require.NoError(t, err)

			assert.Equal(t, licence.Verdict{Kind: licence.Accepted, Licences: []string{"BSD-3-Clause"}}, v)
		})
	}
}

// moduleDir writes files, keyed by slash-separated name, into a new directory and returns it.
func moduleDir(t *testing.T, files map[string]string) string {
	t.Helper()

	dir := t.TempDir()

	for name, content := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o750))
		require.NoError(t, os.WriteFile(p, []byte(content), 0o600))
	}

	return dir
}

// text returns the licence text testdata holds for id.
func text(t *testing.T, id string) string {
	t.Helper()

	data, err := os.ReadFile(filepath.Join("testdata", id+".txt"))
	require.NoError(t, err)

	return string(data)
}
