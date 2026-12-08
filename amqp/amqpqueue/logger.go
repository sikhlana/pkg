package amqpqueue

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"

	amqp "github.com/rabbitmq/amqp091-go"
)

// consumingLine starts the line go-rabbitmq logs once a consumer has started consuming, its only signal of it.
const consumingLine = "Processing messages on"

// libraryLogger hands go-rabbitmq's publisher and consumer log lines to the connector's logger, warnings and errors at
// Warn and the rest at Debug, closes started the first time a consumer reports it's consuming, and hands closed each
// AMQP exception a warning or an error line carries, such as the one its channel was closed with. Fatalf never exits.
type libraryLogger struct {
	logger  *slog.Logger
	started chan struct{}
	closed  func(err *amqp.Error)
	once    sync.Once
}

// Fatalf logs the line at Warn.
func (l *libraryLogger) Fatalf(format string, v ...any) {
	l.exceptions(v)
	l.log(slog.LevelWarn, format, v)
}

// Errorf logs the line at Warn.
func (l *libraryLogger) Errorf(format string, v ...any) {
	l.exceptions(v)
	l.log(slog.LevelWarn, format, v)
}

// Warnf logs the line at Warn.
func (l *libraryLogger) Warnf(format string, v ...any) {
	l.exceptions(v)
	l.log(slog.LevelWarn, format, v)
}

// Infof logs the line at Debug, and signals started when it reports consuming.
func (l *libraryLogger) Infof(format string, v ...any) {
	if l.started != nil && strings.HasPrefix(format, consumingLine) {
		l.once.Do(func() { close(l.started) })
	}

	l.log(slog.LevelDebug, format, v)
}

// Debugf logs the line at Debug.
func (l *libraryLogger) Debugf(format string, v ...any) {
	l.log(slog.LevelDebug, format, v)
}

// exceptions hands closed every AMQP exception among a line's arguments.
func (l *libraryLogger) exceptions(v []any) {
	if l.closed == nil {
		return
	}

	for _, arg := range v {
		if err, ok := arg.(error); ok {
			if e, isAMQP := errors.AsType[*amqp.Error](err); isAMQP {
				l.closed(e)
			}
		}
	}
}

// log formats the line and logs it at level.
func (l *libraryLogger) log(level slog.Level, format string, v []any) {
	ctx := context.Background()

	if !l.logger.Enabled(ctx, level) {
		return
	}

	l.logger.LogAttrs(ctx, level, "go-rabbitmq", slog.String("text", fmt.Sprintf(format, v...)))
}
