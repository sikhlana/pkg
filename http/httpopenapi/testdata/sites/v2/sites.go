// Package sites is a test package at a major-version import path, ending in v2, whose name isn't its path's last
// element.
package sites

// ListResponse shares its name with users.ListResponse.
type ListResponse struct {
	Sites []string `json:"sites"`
}

// Item is a generic type argument sharing its name with users.Item.
type Item struct {
	Host string `json:"host"`
}
