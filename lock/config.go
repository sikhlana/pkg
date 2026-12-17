package lock

// Config is lock's operator config. An app's lock section embeds it, squashed, beside each store's section, which it
// marks validate:"-" so a store the mode doesn't select is never checked.
type Config struct {
	// Mode names the store that keeps the locks, among those the app registers. Unset, it resolves to the only
	// registered store; with several registered it's required.
	Mode string `mapstructure:"mode"`
}
