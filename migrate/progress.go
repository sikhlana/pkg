package migrate

import (
	"context"
	"log/slog"
	"time"
)

// progress is the [slog.Handler] one run gives goose, whose verbose log is the only sign it gives of a file starting or
// completing and holds every statement it runs. It passes nothing on: it writes a line of its own to logger for the two
// records it knows, and drops the rest, so no statement reaches the log through a record this module didn't expect.
type progress struct {
	logger *slog.Logger

	// started is the version a line said was being applied.
	started int64

	// applied is the versions of the files that completed, in order.
	applied []int64
}

// Enabled reports whether goose's records reach the handler, which they do whatever logger accepts, since a run takes
// the completed files from them.
func (*progress) Enabled(_ context.Context, level slog.Level) bool {
	return level >= slog.LevelInfo
}

// Handle turns goose's record of a file's first statement into a line saying the file is being applied, and its record
// of a completed file into one saying it was.
func (p *progress) Handle(ctx context.Context, r slog.Record) error {
	var (
		version int64
		file    string
		seconds float64
	)

	r.Attrs(func(a slog.Attr) bool {
		switch a.Key {
		case "version":
			version, _ = a.Value.Any().(int64)
		case "source":
			file = a.Value.String()
		case "duration_seconds":
			seconds, _ = a.Value.Any().(float64)
		}

		return true
	})

	switch r.Message {
	case "executing statement":
		p.start(ctx, version, file)
	case "migration completed":
		// A file with no statements completes without having executed one.
		p.start(ctx, version, file)
		p.applied = append(p.applied, version)
		p.logger.LogAttrs(ctx, slog.LevelInfo, "migration applied",
			slog.Int64("version", version),
			slog.String("file", file),
			slog.Duration("duration", time.Duration(seconds*float64(time.Second))),
		)
	}

	return nil
}

// WithAttrs returns p: goose adds no attributes this module reads.
func (p *progress) WithAttrs([]slog.Attr) slog.Handler {
	return p
}

// WithGroup returns p, as [progress.WithAttrs] does.
func (p *progress) WithGroup(string) slog.Handler {
	return p
}

// start says the file of version is being applied, the first time it's called for it.
func (p *progress) start(ctx context.Context, version int64, file string) {
	if p.started == version {
		return
	}

	p.started = version
	p.logger.LogAttrs(ctx, slog.LevelInfo, "applying migration",
		slog.Int64("version", version), slog.String("file", file))
}
