package notifications

import (
	"context"
)

type PermissionActions struct {
	Read     func(context.Context) (string, error)
	Open     func(context.Context) error
	SendTest func(context.Context) error
}
