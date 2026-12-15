package history

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"strings"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/internal/store"
)

// These fields, their order and their JSON tags are part of the signed bytes.
type cursor struct {
	SearchAfter string `json:"search_after,omitempty"`
	Inst        string `json:"i"`
	Filter      string `json:"f"`
	Upper       int64  `json:"u"`
	After       int64  `json:"a"`
	AfterTime   int64  `json:"t"`
}

// Bind the normalized input, never the page size. List predates search and
// uses a truncated URL-safe digest and its own diagnostics.
type binding struct {
	key, invalid, expired, conflict string
}

func digest(v any) [sha256.Size]byte {
	b, _ := json.Marshal(v)
	return sha256.Sum256(b)
}

func listBinding(v any) binding {
	sum := digest(v)
	return binding{
		key:      base64.RawURLEncoding.EncodeToString(sum[:12]),
		invalid:  "malformed cursor",
		expired:  "the cursor belongs to an earlier instance",
		conflict: "the filter differs from the one the cursor was made with",
	}
}

func searchBinding(scope string, v any) binding {
	sum := digest(v)
	return binding{
		key:      scope + ":" + hex.EncodeToString(sum[:]),
		invalid:  "invalid " + scope + " cursor",
		expired:  scope + " cursor belongs to another instance",
		conflict: scope + " query changed",
	}
}

func (h *Records) mac(body []byte) []byte {
	m := hmac.New(sha256.New, h.key)
	m.Write(body)
	return m.Sum(nil)
}

func (h *Records) seal(c cursor) string {
	b, _ := json.Marshal(c)
	enc := base64.RawURLEncoding
	return enc.EncodeToString(b) + "." + enc.EncodeToString(h.mac(b))
}

// Authenticate the entire body before reporting an instance or filter mismatch.
func (h *Records) resume(query binding, token string) (cursor, *fault.Error) {
	if token == "" {
		return cursor{Inst: h.instance, Filter: query.key}, nil
	}
	var c cursor
	body, tag, ok := strings.Cut(token, ".")
	enc := base64.RawURLEncoding
	b, err1 := enc.DecodeString(body)
	sum, err2 := enc.DecodeString(tag)
	switch {
	case !ok || err1 != nil || err2 != nil || !hmac.Equal(sum, h.mac(b)) || json.Unmarshal(b, &c) != nil:
		return c, fault.New(api.CodeInvalidArgument, query.invalid)
	case c.Inst != h.instance:
		return c, fault.New(api.CodeResourceExpired, query.expired)
	case c.Filter != query.key:
		return c, fault.New(api.CodeConflict, query.conflict)
	}
	return c, nil
}

func (h *Records) next(c cursor, newest int64, last store.HistoryItem, order api.HistorySearchSort) string {
	if c.Upper == 0 {
		c.Upper = newest
	}
	c.After, c.AfterTime = last.Seq, last.OrderMs
	if order == api.HistorySearchSortRecentUse {
		c.AfterTime = last.RecentUseOrderMs()
	}
	return h.seal(c)
}
