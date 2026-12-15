// Package devices owns pairing offers, candidate retries and trust decisions.
// Pairing proves possession of a ticket. Only explicit approval grants trust.
package devices

import (
	"strings"
	"sync"
	"time"

	"github.com/uniclipboard/unic/internal/identity"
	"github.com/uniclipboard/unic/internal/rendezvous"
)

// Offers serializes redemption, expiry and replacement with state publication.
// A timer identifies its own offer by pointer. It cannot expire its successor.
type Offers struct {
	mu                *sync.Mutex
	changed           func()
	current           *offer
	service, override *rendezvous.Client
}

type offer struct {
	backend string
	token   []byte
	text    string
	code    rendezvous.Code
	timer   *time.Timer
}

func NewOffers(mu *sync.Mutex, service *rendezvous.Client, changed func()) *Offers {
	if service == nil {
		service = rendezvous.NewWithURL("")
	}
	return &Offers{mu: mu, service: service, changed: changed}
}

func (o *Offers) ServiceLocked(url string) *rendezvous.Client {
	url = strings.TrimRight(url, "/")
	if url == "" {
		return o.service
	}
	if o.override == nil || o.override.URL != url {
		o.override = rendezvous.NewWithURL(url)
	}
	return o.override
}

func (o *Offers) live(now time.Time) *offer {
	if t := o.current; t != nil && now.Before(t.code.Expires) {
		return t
	}
	return nil
}

func (o *Offers) CodeLocked(now time.Time) rendezvous.Code {
	if t := o.live(now); t != nil && t.code.Code != "" {
		return t.code
	}
	return rendezvous.Code{}
}

func (o *Offers) TicketLocked(backend string) (string, int64) {
	if t := o.live(time.Now()); t != nil && t.backend == backend {
		return t.text, t.code.Expires.UnixMilli()
	}
	return "", 0
}

// OfferMaxLifetime bounds the valid lifetime of any newly issued pairing code
// or standalone pairing ticket. Devices enforces this cap on installation and
// checks it on redemption.
const OfferMaxLifetime = rendezvous.MaxLifetime

func capOfferExpiry(requested, now time.Time) time.Time {
	limit := now.Add(OfferMaxLifetime)
	if requested.IsZero() || requested.After(limit) {
		return limit
	}
	return requested
}

// InstallLocked installs a new pairing offer, capping its expiry to
// OfferMaxLifetime, and returns the previous code (for best-effort withdrawal
// outside the lock) plus the effective expiry deadline. A standalone ticket
// never has a public code or an expiry event.
func (o *Offers) InstallLocked(backend string, t rendezvous.Ticket, code rendezvous.Code) (string, time.Time) {
	now := time.Now()
	code.Expires = capOfferExpiry(code.Expires, now)
	next := &offer{backend: backend, token: t.Token, text: t.Text(), code: code}
	if code.Code != "" {
		next.timer = time.AfterFunc(max(time.Until(code.Expires), 0), func() {
			o.mu.Lock()
			defer o.mu.Unlock()
			if o.current == next && next.timer != nil {
				o.WithdrawLocked()
			}
		})
	}
	return o.replace(next), code.Expires
}

func (o *Offers) StopTimerLocked() {
	if t := o.current; t != nil && t.timer != nil {
		t.timer.Stop()
		t.timer = nil
	}
}

func (o *Offers) replace(next *offer) string {
	var old string
	if o.current != nil {
		old = o.current.code.Code
		o.StopTimerLocked()
	}
	o.current = next
	if old != "" || next != nil && next.code.Code != "" {
		o.changed()
	}
	return old
}

func (o *Offers) WithdrawLocked() string { return o.replace(nil) }

func (o *Offers) RedeemLocked(backend string, transcript [32]byte, proof []byte) (string, bool) {
	t := o.live(time.Now())
	if t == nil || t.backend != backend || identity.VerifyPairProof(t.token, transcript, proof) != nil {
		return "", false
	}
	return o.WithdrawLocked(), true
}
