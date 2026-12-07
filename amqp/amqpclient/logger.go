package amqpclient

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"strconv"
	"strings"

	"go.saifmahmud.name/pkg/url/urlmask"
)

// libraryLogger hands go-rabbitmq's log output, its connect, reconnect and close reports, to a connection's logger,
// as records with a fixed message and the formatted line under text. Errors and fatals log at Error, warnings at Warn,
// and info and debug lines at Debug. Fatalf never exits.
type libraryLogger struct {
	logger *slog.Logger
}

// Fatalf logs the line at Error. go-rabbitmq's logger contract would exit, which a library never should.
func (l libraryLogger) Fatalf(format string, v ...any) {
	l.log(slog.LevelError, format, v)
}

func (l libraryLogger) Errorf(format string, v ...any) {
	l.log(slog.LevelError, format, v)
}

func (l libraryLogger) Warnf(format string, v ...any) {
	l.log(slog.LevelWarn, format, v)
}

// Infof logs the line at Debug: go-rabbitmq's info lines narrate every wait and close.
func (l libraryLogger) Infof(format string, v ...any) {
	l.log(slog.LevelDebug, format, v)
}

func (l libraryLogger) Debugf(format string, v ...any) {
	l.log(slog.LevelDebug, format, v)
}

// log formats the line, masking the URLs its arguments may carry, and logs it at level.
func (l libraryLogger) log(level slog.Level, format string, v []any) {
	ctx := context.Background()

	if !l.logger.Enabled(ctx, level) {
		return
	}

	args := make([]any, len(v))

	for i, arg := range v {
		args[i] = mask(arg)
	}

	l.logger.LogAttrs(ctx, level, "amqp client", slog.String("text", fmt.Sprintf(format, args...)))
}

// mask returns arg safe to format: a string that parses as a URL with user info masked through urlmask, an error
// carrying a *url.Error as its text with each such error's URL masked, and anything else as it is. A *url.Error's URL
// is masked whether or not it parses, since an address amqp091 couldn't parse is exactly when one turns up.
func mask(arg any) any {
	switch a := arg.(type) {
	case string:
		if u, err := url.Parse(a); err != nil || u.User == nil {
			return a
		}

		return urlmask.Raw(a)
	case error:
		urlErrs := urlErrors(a, nil)

		if len(urlErrs) == 0 {
			return a
		}

		text := a.Error()

		for _, e := range urlErrs {
			masked := urlmask.Raw(e.URL)
			text = strings.ReplaceAll(text, strconv.Quote(e.URL), strconv.Quote(masked))
			text = strings.ReplaceAll(text, e.URL, masked)
		}

		return text
	default:
		return arg
	}
}

// urlErrors appends every *url.Error in err's tree to found and returns it.
func urlErrors(err error, found []*url.Error) []*url.Error {
	if e, isURLErr := err.(*url.Error); isURLErr { //nolint:errorlint // the walk below visits every wrapped error
		found = append(found, e)
	}

	switch u := err.(type) { //nolint:errorlint // unwrapping by hand, to reach every branch of a join
	case interface{ Unwrap() error }:
		if inner := u.Unwrap(); inner != nil {
			found = urlErrors(inner, found)
		}
	case interface{ Unwrap() []error }:
		for _, inner := range u.Unwrap() {
			found = urlErrors(inner, found)
		}
	}

	return found
}
