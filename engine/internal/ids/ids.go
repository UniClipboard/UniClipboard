// Package ids generates opaque handles and scopes transient IDs to one running node.
package ids

import (
	"crypto/rand"
	"encoding/hex"
	"strings"
)

// Instance changes with every New. Prefixing transient handles lets
// their owners distinguish stale instance handles from unknown inputs.
type Instance string

func (id Instance) Next() string { return string(id) + "-" + Hex(8) }

func (id Instance) Foreign(value string) bool { return !strings.HasPrefix(value, string(id)+"-") }

func Hex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
