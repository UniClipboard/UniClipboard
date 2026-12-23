package devices

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
)

type InputKind uint8

const (
	Invalid InputKind = iota
	TemporaryLabel
	Code
	Ticket
)

var (
	temporaryLabel = regexp.MustCompile(`^\d{4}$`)
	pairCode       = regexp.MustCompile(`^\d{3}-?\d{3}$`)
	pairTicket     = regexp.MustCompile(`^unic-pair:\S+$`)
)

func Classify(text string) InputKind {
	text = strings.TrimSpace(text)
	switch {
	case pairCode.MatchString(text):
		return Code
	case pairTicket.MatchString(text):
		return Ticket
	case temporaryLabel.MatchString(text):
		return TemporaryLabel
	}
	return Invalid
}

type Join struct{ ID, Fingerprint string }

// Pairing keeps short-lived secrets out of the device catalogue. Closing
// the sheet also invalidates pending results for the previous backend.
type Pairing struct {
	Backend                        string
	Join                           *Join
	known                          map[string]int64
	generation                     uint64
	Code                           string
	Expires                        time.Time
	Ticket                         string
	CodeAttempted, TicketAttempted bool
}

// Sheet identifies one opening, including its selected backend and nearby
// window. A callback from a closed or replaced sheet cannot cast a vote.
type Sheet struct {
	generation uint64
	nearby     *nearbySession
}

func (s *Session) Sheet() Sheet {
	return Sheet{generation: s.Pairing.generation, nearby: s.Discovery.active}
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

func (p *Pairing) Due(visible, ticket bool, now time.Time) InputKind {
	if !visible || p.Backend == "" {
		return Invalid
	}
	if ticket {
		if p.Ticket == "" && !p.TicketAttempted {
			return Ticket
		}
	} else if p.Code == "" && !p.CodeAttempted || p.Code != "" && !now.Before(p.Expires) {
		return Code
	}
	return Invalid
}

func (s *Session) Invite(client *api.Client, kind InputKind) Write {
	p := &s.Pairing
	if s.recovering || p.Backend == "" {
		return Write{}
	}
	backend, generation := p.Backend, p.generation
	var code api.Code
	var ticket string
	switch kind {
	case Code:
		p.CodeAttempted = true
	case Ticket:
		p.TicketAttempted = true
	default:
		return Write{}
	}
	return Write{work: func(ctx context.Context) error {
		var err error
		if kind == Code {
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
			if kind == Code && !time.Now().Before(p.Expires) {
				p.Code, p.Expires = "", time.Time{}
			}
			return
		}
		if kind == Code {
			p.Code, p.Expires = code.Code, code.Expires()
			p.Ticket, p.TicketAttempted = "", false
		} else {
			p.Ticket = ticket
		}
	}}
}

// ChangeBackend invalidates the previous channel's invitation and any
// response still in flight. Only a visible invitation owns a service code.
func (p *Pairing) ChangeBackend(client *api.Client, id string, inviting bool) func(context.Context) func() {
	p.Backend = id
	if inviting {
		return p.Cancel(client)
	}
	p.ResetInvitation()
	return nil
}

func (p *Pairing) Cancel(client *api.Client) func(context.Context) func() {
	p.ResetInvitation()
	return func(ctx context.Context) func() {
		_ = client.CancelCode(ctx)
		return func() {}
	}
}

func (p *Pairing) Connect(client *api.Client, input, candidateBackend string) Write {
	backend, generation := p.Backend, p.generation
	kind := Classify(input)
	if candidateBackend == "" && kind != Code && kind != Ticket {
		return Write{}
	}
	var result api.PairResult
	return Write{work: func(ctx context.Context) error {
		var err error
		switch {
		case candidateBackend != "":
			result, err = client.PairCandidate(ctx, input, candidateBackend)
		case kind == Code:
			result, err = client.JoinVia(ctx, input, backend)
		default:
			result, err = client.PairVia(ctx, input, backend)
		}
		return err
	}, resolve: func(err error) {
		if err == nil && generation == p.generation {
			p.Join = &Join{ID: result.ID, Fingerprint: result.Fingerprint}
		}
	}}
}

func Scope(cross bool) desktopmodel.PairingChoice {
	if cross {
		return desktopmodel.AllowBoth
	}
	return desktopmodel.AllowLAN
}
