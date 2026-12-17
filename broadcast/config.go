package broadcast

// Config is broadcast's operator config. An app's broadcast section embeds it, squashed, beside each backend's
// section, which it marks validate:"-" so a backend the mode doesn't select is never checked.
type Config struct {
	// Mode names the backend that carries broadcasts, among those the app registers. Unset, it resolves to the only
	// registered backend; with several registered it's required.
	Mode string `mapstructure:"mode"`
}
