package devices

import (
	"context"
	"slices"
	"time"

	port "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/devices"
	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
)

// Pairing keeps short-lived secrets out of the device catalogue. Closing
// the sheet also invalidates pending results for the previous backend.
type Pairing struct {
	port.PairingState
	client     *api.Client
	known      map[string]int64
	generation uint64
}

// Sheet identifies a pairing visit and its active discovery stream.
func (s *Session) Sheet() port.Sheet {
	return port.Sheet{Invitation: s.Pairing.generation, Discovery: s.Discovery.generation}
}

func (s *Session) OpenPairing(preferred string, available []string) {
	p := &s.Pairing
	p.known = make(map[string]int64, len(s.reviews))
	for _, r := range s.reviews {
		p.known[r.ID] = r.Revision
	}
	if preferred != "" && slices.Contains(available, preferred) {
		p.Backend = preferred
	} else if !slices.Contains(available, p.Backend) {
		p.Backend = ""
		if len(available) > 0 {
			p.Backend = available[0]
		}
	}
}

func (p *Pairing) Close() {
	p.known = nil
	p.Join = nil
	p.ResetInvitation()
}

func (p *Pairing) ResetInvitation() {
	p.generation++
	p.Code, p.Ticket, p.Expires = "", "", time.Time{}
	p.CodeAttempted, p.TicketAttempted = false, false
}

func (s *Session) Inline(task, targetID string) string {
	if task == "nearby" {
		n := s.Discovery.State
		if n.Status == "review" && s.requests[n.PeerID].source.LANRequestID != "" {
			return n.PeerID
		}
		return ""
	}
	if task != "invite" && task != "wait" {
		return ""
	}
	p := &s.Pairing
	if p.Join != nil {
		return p.Join.ID
	}
	for _, r := range s.reviews {
		if rev, known := p.known[r.ID]; known && rev == r.Revision {
			continue
		}
		if targetID != "" && targetID != r.ID {
			continue
		}
		if r.ByCode || p.Backend == "" || len(r.Paths) == 0 || slices.ContainsFunc(r.Paths, func(path engineapi.DeviceBinding) bool { return path.InstanceID == p.Backend }) {
			return r.ID
		}
	}
	return ""
}

func (p *Pairing) Deadline(visible, ticket bool) time.Time {
	if !visible || ticket || p.Backend == "" || p.Code == "" {
		return time.Time{}
	}
	return p.Expires
}

func (p *Pairing) Due(visible, ticket bool, now time.Time) port.InputKind {
	if !visible || p.Backend == "" {
		return port.Invalid
	}
	if ticket {
		if p.Ticket == "" && !p.TicketAttempted {
			return port.Ticket
		}
	} else if p.Code == "" && !p.CodeAttempted || p.Code != "" && !now.Before(p.Expires) {
		return port.Code
	}
	return port.Invalid
}

func (s *Session) Invite(kind port.InputKind) port.Write {
	client := s.client
	p := &s.Pairing
	if s.recovering || p.Backend == "" {
		return nil
	}
	backend, generation := p.Backend, p.generation
	var code api.Code
	var ticket string
	switch kind {
	case port.Code:
		if !time.Now().Before(p.Expires) {
			p.Code, p.Expires = "", time.Time{}
		}
		p.CodeAttempted = true
	case port.Ticket:
		p.TicketAttempted = true
	default:
		return nil
	}
	return write{work: func(ctx context.Context) error {
		var err error
		if kind == port.Code {
			code, err = client.NewCodeVia(ctx, backend)
		} else {
			ticket, err = client.ExportTicketVia(ctx, backend)
		}
		return err
	}, resolve: func(err error) {
		if p.generation != generation || backend != p.Backend {
			return
		}
		if err != nil {
			if kind == port.Code && !time.Now().Before(p.Expires) {
				p.Code, p.Expires = "", time.Time{}
			}
			return
		}
		if kind == port.Code {
			p.Code, p.Expires = code.Code, code.Expires()
			p.Ticket, p.TicketAttempted = "", false
		} else {
			p.Ticket = ticket
		}
	}}
}

// ChangeBackend invalidates the previous channel's invitation and any
// response still in flight. Only a visible invitation owns a service code.
func (p *Pairing) ChangeBackend(id string, inviting bool) func(context.Context) func() {
	p.Backend = id
	if inviting {
		return p.Cancel()
	}
	p.ResetInvitation()
	return nil
}

func (p *Pairing) Cancel() func(context.Context) func() {
	client := p.client
	p.ResetInvitation()
	return func(ctx context.Context) func() {
		_ = client.CancelCode(ctx)
		return func() {}
	}
}

func (p *Pairing) Connect(input, candidateBackend string) port.Write {
	client := p.client
	backend, generation := p.Backend, p.generation
	kind := port.Classify(input)
	if candidateBackend == "" && kind != port.Code && kind != port.Ticket {
		return nil
	}
	var result api.PairResult
	return write{work: func(ctx context.Context) error {
		var err error
		switch {
		case candidateBackend != "":
			result, err = client.PairCandidate(ctx, input, candidateBackend)
		case kind == port.Code:
			result, err = client.JoinVia(ctx, input, backend)
		default:
			result, err = client.PairVia(ctx, input, backend)
		}
		return err
	}, resolve: func(err error) {
		if err == nil && generation == p.generation {
			p.Join = &port.Join{ID: result.ID, Fingerprint: result.Fingerprint}
		}
	}}
}

func (p *Pairing) Bind() port.Pairing {
	return port.Pairing{PairingState: &p.PairingState, PairingActions: p}
}
