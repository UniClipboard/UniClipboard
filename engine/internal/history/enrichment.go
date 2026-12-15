package history

import (
	"slices"

	"github.com/uniclipboard/unic/plugin"
)

const (
	priorityLimit   = 128
	backgroundLimit = 256
)

// Enrichment identifies one pending invocation. Manual requests force a
// refresh. A commit never supersedes a user request for the same item.
type Enrichment struct {
	HistoryID, PluginID string
	Trigger             string
	AuditGeneration     int64
}

type enrichmentSubject struct{ historyID, pluginID string }

// EnrichmentQueue is owned by History under its scheduler lock. A subject has
// one request and one position in either FIFO. Its zero value is empty.
type EnrichmentQueue struct {
	priority, background []enrichmentSubject
	pending              map[enrichmentSubject]enrichmentRequest
}

type enrichmentRequest struct {
	trigger    string
	generation int64
}

func (q *EnrichmentQueue) Push(job Enrichment) bool {
	key := enrichmentSubject{job.HistoryID, job.PluginID}
	previous, exists := q.pending[key]
	if exists {
		if job.Trigger == plugin.EnrichTriggerOnCommit {
			return false
		}
		if previous.trigger != plugin.EnrichTriggerOnCommit {
			if job.Trigger == plugin.EnrichTriggerManual {
				previous.trigger = job.Trigger
				q.pending[key] = previous
			}
			return false
		}
		i := slices.Index(q.background, key)
		q.background = slices.Delete(q.background, i, i+1)
	}
	queue, limit := &q.priority, priorityLimit
	if job.Trigger == plugin.EnrichTriggerOnCommit {
		queue, limit = &q.background, backgroundLimit
	}
	// A promotion moves an already accepted job without evicting another.
	if !exists && len(*queue) >= limit {
		q.dropFirst(queue)
	}
	if q.pending == nil {
		q.pending = make(map[enrichmentSubject]enrichmentRequest)
	}
	q.pending[key] = enrichmentRequest{job.Trigger, job.AuditGeneration}
	*queue = append(*queue, key)
	return !exists
}

func (q *EnrichmentQueue) dropFirst(queue *[]enrichmentSubject) {
	delete(q.pending, (*queue)[0])
	(*queue)[0] = enrichmentSubject{}
	*queue = (*queue)[1:]
}

func (q *EnrichmentQueue) Pop() (Enrichment, bool) {
	queue := &q.priority
	if len(*queue) == 0 {
		queue = &q.background
	}
	if len(*queue) == 0 {
		return Enrichment{}, false
	}
	key := (*queue)[0]
	req := q.pending[key]
	q.dropFirst(queue)
	return Enrichment{key.historyID, key.pluginID, req.trigger, req.generation}, true
}
