package plugins

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

const processorBudget = 200 * time.Millisecond

// Processing keeps the requested sync flag visible to later processors. A
// failed block_sync step separately vetoes dispatch for the rest of this item.
type Processing struct {
	policy  plugin.Policy
	blocked bool
}

func NewProcessing(persist bool) Processing {
	return Processing{policy: plugin.Policy{Persist: persist, Sync: true}}
}

func (p *Processing) Policy() plugin.Policy {
	v := p.policy
	v.Sync = v.Sync && !p.blocked
	return v
}

type Step struct {
	Started       time.Time
	Duration      time.Duration
	Err           error
	TimedOut      bool
	Reason        string
	SyncBefore    bool
	SyncAfter     bool
	ExpireSeconds int64
}

func (p *Processing) Run(ctx context.Context, proc *Processor, process func(context.Context, *Patch) error) Step {
	s := Step{SyncBefore: p.policy.Sync}
	call, release := proc.gate.Enter(ctx, processorBudget)
	if release == nil {
		// This item selected the processor before detachment. Preserve its
		// failure policy without reporting an invocation or a queue timeout.
		if proc.gate.Retired() {
			s.Err = context.Canceled
		} else {
			s.Duration, s.TimedOut = processorBudget, true
		}
		s.SyncAfter = s.SyncBefore && !proc.BlockSync
	} else {
		defer release()
		patch := &Patch{policy: p.policy}
		patch.policy.Tags = slices.Clip(p.policy.Tags)
		s.Started = time.Now()
		s.Err = Invoke(call, process, patch)
		s.Duration = time.Since(s.Started)
		sealErr := patch.seal()
		s.Reason = patch.reason
		callErr := call.Err()
		s.TimedOut = errors.Is(callErr, context.DeadlineExceeded)
		s.Err = cmp.Or(s.Err, sealErr, callErr)
		if proc.gate.Retired() {
			s.Reason = ""
			s.Err = cmp.Or(s.Err, context.Canceled)
		}
		if s.Err == nil {
			p.policy = patch.policy
			s.ExpireSeconds = int64(p.policy.ExpireAfter / time.Second)
		}
	}
	if proc.BlockSync && (s.TimedOut || s.Err != nil) {
		p.blocked = true
	}
	if release != nil {
		s.SyncAfter = p.Policy().Sync
	}
	return s
}

// Patch borrows immutable tags. Only an actual edit takes a private copy.
// A successful step transfers the patch without another snapshot.
type Patch struct {
	invocation
	policy plugin.Policy
	reason string
}

func (p *Patch) Policy() plugin.Policy {
	p.mu.Lock()
	defer p.mu.Unlock()
	v := p.policy
	v.Tags = slices.Clone(v.Tags)
	return v
}

func (p *Patch) SetAuditReason(code string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.sealed && p.reason == "" {
		p.reason = code
	}
}

const processingEnded = "the processing context has ended"

func (p *Patch) AddTag(tag string) error    { return p.tag(tag, true) }
func (p *Patch) RemoveTag(tag string) error { return p.tag(tag, false) }

func (p *Patch) tag(tag string, add bool) error {
	return p.change(processingEnded, func() error {
		if tag == "" || len(tag) > rpc.MaxTagBytes || !utf8.ValidString(tag) {
			return fault.New(api.CodeInvalidArgument, "invalid tag")
		}
		tags := p.policy.Tags
		index, found := slices.BinarySearch(tags, tag)
		switch {
		case found == add:
			return nil
		case !add:
			p.policy.Tags = slices.Delete(slices.Clone(tags), index, index+1)
		case len(tags) >= rpc.MaxTags:
			return fault.New(api.CodeLimitExceeded, "too many tags")
		default:
			p.policy.Tags = slices.Insert(tags, index, tag)
		}
		return nil
	})
}

func (p *Patch) SetPersist(v bool) error {
	return p.change(processingEnded, func() error { p.policy.Persist = v; return nil })
}

func (p *Patch) SetSync(v bool) error {
	return p.change(processingEnded, func() error { p.policy.Sync = v; return nil })
}

func (p *Patch) SetExpire(v time.Duration) error {
	return p.change(processingEnded, func() error {
		if v <= 0 || v%time.Millisecond != 0 {
			return fault.New(api.CodeInvalidArgument, "expiry must be positive whole milliseconds")
		}
		p.policy.ExpireAfter = v
		return nil
	})
}
