package v1migration

import "context"

// FreeBSD has no v1 system credential store. Imported profiles can still use
// the old passphrase supplied by the caller.
func ReadSecretContext(ctx context.Context, _, _ string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return nil, credentialError("system credentials are unavailable on FreeBSD; use the old passphrase")
}
