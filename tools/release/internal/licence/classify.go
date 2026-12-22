// Package licence checks that the dependencies a module builds carry an accepted licence: it lists them with the go
// command and classifies the licence files at each one's root with github.com/google/licensecheck.
package licence

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/google/licensecheck"
)

// minCoverage is the share of a licence file's text, in percent, known licences must cover for the file to count as
// recognised: pkg.go.dev's threshold.
const minCoverage = 75

// Kind is a classification's outcome. The zero Kind is [Unrecognised], so an unset verdict fails.
type Kind int

// The outcomes of [Classify].
const (
	// Unrecognised means no licence file, or one whose text known licences don't cover enough.
	Unrecognised Kind = iota
	// Accepted means every licence file is recognised and every licence found is on the accepted list.
	Accepted
	// NotAccepted means a licence found isn't on the accepted list.
	NotAccepted
)

// Verdict is the classification of one module's licence files.
type Verdict struct {
	Kind Kind
	// Licences are the licence IDs found, sorted: every one for [Accepted], only those not accepted for [NotAccepted],
	// and none for [Unrecognised].
	Licences []string
	// Unrecognised names, sorted, the licence files known licences don't cover enough, for an [Unrecognised] verdict;
	// it's empty when there's no licence file at all.
	Unrecognised []string
}

// accepted reports whether id, a licensecheck licence ID, is on the accepted list.
func accepted(id string) bool {
	switch id {
	case "MIT", "BSD-2-Clause", "BSD-3-Clause", "0BSD", "ISC", "Apache-2.0", "Zlib", "Unlicense", "CC0-1.0", "MPL-2.0":
		return true
	default:
		return false
	}
}

// Classify scans the licence files at dir's root, the file names pkg.go.dev reads, and fails closed, so a misread can
// only block. Any match outside the accepted list makes the verdict [NotAccepted], even beside an accepted licence.
// Otherwise any licence file whose text known licences cover less than 75 percent, pkg.go.dev's threshold, or no
// licence file at all, makes it [Unrecognised]; only when every licence file is covered enough is it [Accepted].
func Classify(dir string) (Verdict, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return Verdict{}, fmt.Errorf("listing %s: %w", dir, err)
	}

	var found, rejected, uncovered []string

	files := 0

	for _, e := range entries {
		if e.IsDir() || !isLicenceFile(e.Name()) {
			continue
		}

		files++

		var cov licensecheck.Coverage

		if cov, err = scan(filepath.Join(dir, e.Name())); err != nil {
			return Verdict{}, err
		}

		if cov.Percent < minCoverage {
			uncovered = append(uncovered, e.Name())
		}

		for _, m := range cov.Match {
			found = append(found, m.ID)

			if !accepted(m.ID) {
				rejected = append(rejected, m.ID)
			}
		}
	}

	switch {
	case len(rejected) > 0:
		return Verdict{Kind: NotAccepted, Licences: sortedSet(rejected)}, nil
	case files == 0 || len(uncovered) > 0:
		return Verdict{Kind: Unrecognised, Unrecognised: sortedSet(uncovered)}, nil
	default:
		return Verdict{Kind: Accepted, Licences: sortedSet(found)}, nil
	}
}

func scan(file string) (licensecheck.Coverage, error) {
	text, err := os.ReadFile(file)
	if err != nil {
		return licensecheck.Coverage{}, fmt.Errorf("reading %s: %w", file, err)
	}

	return licensecheck.Scan(text), nil
}

// isLicenceFile reports whether name is one of the licence file names pkg.go.dev reads (pkgsite's
// internal/licenses.FileNames), matched as pkgsite matches them: the whole name, ignoring case.
func isLicenceFile(name string) bool {
	switch strings.ToLower(name) {
	case "copying", "copying.md", "copying.markdown", "copying.txt",
		"copying.lesser", "copying.lesser.md", "copying.lesser.markdown", "copying.lesser.txt",
		"licence", "licence.md", "licence.markdown", "licence.txt",
		"license", "license.md", "license.markdown", "license.txt",
		"license-2.0.txt", "licence-2.0.txt",
		"license-apache", "licence-apache",
		"license-apache-2.0.txt", "licence-apache-2.0.txt",
		"license-mit", "licence-mit",
		"license.mit", "licence.mit",
		"license.code", "licence.code",
		"license.docs", "licence.docs",
		"license.rst", "licence.rst",
		"mit-license", "mit-licence",
		"mit-license.md", "mit-licence.md",
		"mit-license.markdown", "mit-licence.markdown",
		"mit-license.txt", "mit-licence.txt",
		"mit_license", "mit_licence",
		"unlicense", "unlicence":
		return true
	default:
		return false
	}
}

func sortedSet(ids []string) []string {
	slices.Sort(ids)

	return slices.Compact(ids)
}
