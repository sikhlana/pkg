// Package users is a test package at a major-version import path, ending in v2, whose name isn't its path's last
// element.
package users

// ListResponse shares its name with sites.ListResponse.
type ListResponse struct {
	Users []string `json:"users"`
}

// Item is a generic type argument sharing its name with sites.Item.
type Item struct {
	Email string `json:"email"`
}
