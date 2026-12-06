// Package sites is a test package at an unversioned import path, beside testdata/sites/v2's package of the same name.
package sites

// ListResponse shares its package and type name with v2's.
type ListResponse struct {
	Pages []string `json:"pages"`
}

// Item shares its package and type name with v2's.
type Item struct {
	ID string `json:"id"`
}
