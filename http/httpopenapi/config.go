package httpopenapi

// Config is a documented server's operator settings.
type Config struct {
	// ServerURLs are the base URLs the document lists as its servers, in order. Empty leaves the servers out.
	ServerURLs []string `mapstructure:"server_urls" validate:"dive,url"`
}
