package auth

import (
	"fmt"
	"slices"
	"strings"
)

// Permission is what the server lets a caller do. It is the only notion of rights the server
// knows: the scopes of a Basic user, and the roles and permissions of a JWT, are turned into
// permissions when the caller authenticates.
type Permission = string

// The permissions of the server.
const (
	// PermissionRead lets the caller read the registry when anonymous-read is false.
	PermissionRead Permission = "read"
	// PermissionPublish lets the caller upload files and publish a version.
	PermissionPublish Permission = "publish"
	// PermissionDelete and PermissionUpdateProduct are for the routes that will delete or change
	// what is published; no route needs them yet.
	PermissionDelete        Permission = "delete"
	PermissionUpdateProduct Permission = "update-product"
)

// AllPermissions are every permission of the server, as the upload token holds them.
var AllPermissions = []Permission{PermissionRead, PermissionPublish, PermissionDelete, PermissionUpdateProduct}

// DefaultPermissions are held by a Basic user without scopes, and by every token of a JWT
// issuer without permissions.
var DefaultPermissions = []Permission{PermissionRead}

// CheckPermissions returns an error naming the first value of names that is not a permission
// of the server, so that a typo cannot silently take a right away.
func CheckPermissions(names []string) error {
	for _, name := range names {
		if !slices.Contains(AllPermissions, name) {
			return fmt.Errorf("unknown permission %q: use %s", name, strings.Join(AllPermissions, ", "))
		}
	}
	return nil
}

// Allows reports whether principal holds permission.
func (principal *Principal) Allows(permission Permission) bool {
	return principal != nil && slices.Contains(principal.Permissions, permission)
}
