package clientip

// TrustedProxies is the operator's choice of proxies whose X-Forwarded-For entries a Resolver believes. Every switch is
// off by default, so the zero value trusts nothing. List every hop that appends to the header, and the ingress that
// forwards to the server: a request whose remote address isn't trusted resolves to that address.
type TrustedProxies struct {
	// Cloudflare trusts Cloudflare's published edge ranges.
	Cloudflare bool `mapstructure:"cloudflare"`

	// Loopback trusts 127.0.0.0/8 and ::1/128.
	Loopback bool `mapstructure:"loopback"`

	// LinkLocal trusts 169.254.0.0/16 and fe80::/10.
	LinkLocal bool `mapstructure:"link_local"`

	// Private trusts 10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16 and fc00::/7.
	Private bool `mapstructure:"private"`

	// Additional trusts each IP address or CIDR range listed. Zones aren't allowed.
	Additional []string `mapstructure:"additional" validate:"dive,ip|cidr"`
}
