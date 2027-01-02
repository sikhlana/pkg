package publish

import (
	"fmt"
	"strings"

	"go.saifmahmud.name/pkg/cmd/release/internal/report"
)

// Status is what Run did for a module.
type Status string

// Statuses Run reports.
const (
	// StatusReleased means the module's version already had a release.
	StatusReleased Status = "already released"
	// StatusCreated means Run created the release.
	StatusCreated Status = "created"
	// StatusFailed means Run couldn't create the release; Outcome.Err says why.
	StatusFailed Status = "failed"
)

// Outcome is what Run did for one library module.
type Outcome struct {
	Dir string
	// Tag is the tag for the module's VERSION, empty when VERSION is invalid.
	Tag    string
	Status Status
	// Err is why the release failed, for StatusFailed.
	Err error
	// Skipped lists versions VERSION held since the previous release that were never tagged, for StatusCreated. The new
	// release includes their changes.
	Skipped []string
	// ProxyErr is why the module proxy announcement failed, for StatusCreated. It doesn't fail the release.
	ProxyErr error
}

// Report is what Run did.
type Report struct {
	// Outcomes holds one Outcome per library module, sorted by directory.
	Outcomes []Outcome
	// NotPublic reports that Run created releases in a repository GitHub doesn't call public, so it announced none.
	NotPublic bool
	// VisibilityErr is why Run couldn't learn whether the repository is public after creating releases, so it announced
	// none. It doesn't fail the releases.
	VisibilityErr error
}

// Unannounced explains why none of the versions Run created was announced, or returns "" when there's nothing to
// explain.
func (r Report) Unannounced() string {
	const unannounced = "The new versions weren't announced to the module proxy: "

	switch {
	case r.VisibilityErr != nil:
		return unannounced + r.VisibilityErr.Error()
	case r.NotPublic:
		return unannounced + "the repository isn't public"
	}

	return ""
}

// Markdown renders the report for the job summary.
func (r Report) Markdown() string {
	var b strings.Builder

	b.WriteString("## Publish\n\n")

	if len(r.Outcomes) == 0 {
		b.WriteString("No library modules.\n")
		return b.String()
	}

	b.WriteString("| Module | Tag | Result |\n")
	b.WriteString("|--------|-----|--------|\n")

	for _, o := range r.Outcomes {
		result := string(o.Status)

		if o.Err != nil {
			result += ": " + o.Err.Error()
		}

		if len(o.Skipped) > 0 {
			result += "; never released: " + strings.Join(o.Skipped, ", ")
		}

		if o.ProxyErr != nil {
			result += "; module proxy not updated: " + o.ProxyErr.Error()
		}

		fmt.Fprintf(&b, "| %s | %s | %s |\n", o.Dir, o.Tag, report.Cell(result))
	}

	if unannounced := r.Unannounced(); unannounced != "" {
		fmt.Fprintf(&b, "\n%s\n", unannounced)
	}

	return b.String()
}

// SkippedWarning explains o's skipped versions, or returns "" when there are none.
func (o Outcome) SkippedWarning() string {
	if len(o.Skipped) == 0 {
		return ""
	}

	return fmt.Sprintf(
		"%s: VERSION held %s after its previous release, but they were never released; %s includes their changes",
		o.Dir,
		strings.Join(o.Skipped, ", "),
		o.Tag,
	)
}
