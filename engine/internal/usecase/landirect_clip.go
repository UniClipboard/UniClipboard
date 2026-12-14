package usecase

import "github.com/uniclipboard/unic/internal/store"

func (e *Node) lanClipReceived(peer, transfer, view string) bool {
	key := store.DedupKey{Source: peer, Transfer: transfer, View: view}
	e.lifetime.Lock()
	defer e.lifetime.Unlock()
	if _, pending := e.dedupInflight[key]; pending {
		return false
	}
	record := e.dedupRecord(key)
	seen, _, err := e.st.LookupDedup(key, record.NowMs, record.TTLMs)
	return err == nil && seen
}
