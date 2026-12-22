package authorization

import (
	"context"

	"github.com/nivekalara237/local-registry/internal/auth"
)

type Permission string

const (
	PermissionRead    Permission = "read"
	PermissionPublish Permission = "publish"
	PermissionDelete  Permission = "delete"
)

type Authorizer interface {
	Authorize(
		ctx context.Context,
		principal *auth.Principal,
		permissions []Permission,
	) error
}
