package httpaccesslog

import "log/slog"

// Config is one server's access log's operator config.
type Config struct {
	// MinStatus is the lowest status logged, from 100 to 599, such as 500 for server errors alone. Zero, the default,
	// logs every request. A request that was aborted is logged whatever it is.
	MinStatus int `mapstructure:"min_status" validate:"omitempty,min=100,max=599"`

	// Level is the level every line is logged at, whatever its status: debug, info, warn or error, and no level between
	// or beyond them. The default is info, slog's zero level. Debug hides the lines where the app logs at Info, until a
	// run is started with its debug flag.
	Level slog.Level `mapstructure:"level" validate:"oneof=-4 0 4 8"`
}
