//go:build !desktop_e2e

package setuphost

import (
	"context"

	"github.com/uniclipboard/unic/internal/v1migration"
)

func DefaultSourceDirectory() (string, error) { return v1migration.DefaultSource() }
func ReadSourceSecret(ctx context.Context, service, account string) ([]byte, error) {
	return v1migration.ReadSecretContext(ctx, service, account)
}
