package relayclient

import (
	"context"
	"crypto/tls"
	"log/slog"
	"net/http"
	"net/http/httptrace"
	"strconv"
	"strings"
	"sync"
	"time"
)

// CreatePreparation contains the sender's local timings before building the request.
type CreatePreparation struct {
	Queue   time.Duration
	Checks  time.Duration
	Open    time.Duration
	Encrypt time.Duration
}

type createTiming struct {
	started time.Time
	attrs   []slog.Attr
}

func newCreateTiming(prep *CreatePreparation) *createTiming {
	timing := &createTiming{started: time.Now()}
	if prep != nil {
		timing.attrs = append(timing.attrs,
			durationAttr("queue_us", prep.Queue), durationAttr("prepare_checks_us", prep.Checks),
			durationAttr("prepare_open_us", prep.Open), durationAttr("prepare_encrypt_us", prep.Encrypt))
	}
	return timing
}

func durationAttr(key string, d time.Duration) slog.Attr {
	return slog.String(key, strconv.FormatInt(d.Microseconds(), 10))
}

// responseRay returns only the opaque request ID issued by the official origin.
func (c *Client) responseRay(resp *http.Response) string {
	if c.origin != DefaultURL || resp == nil {
		return ""
	}
	ray, _, _ := strings.Cut(resp.Header.Get("CF-Ray"), "-")
	if len(ray) != 16 {
		return ""
	}
	if _, err := strconv.ParseUint(ray, 16, 64); err != nil {
		return ""
	}
	return strings.ToLower(ray)
}

func (c *Client) doControlAttempt(req *http.Request, timing *createTiming, attempt string) (*http.Response, error) {
	if timing == nil {
		return c.httpCli.Do(req)
	}
	started := time.Now()
	var mu sync.Mutex
	var getConn, gotConn, dnsStart, dnsDone, tcpStart, tcpDone, tlsStart, tlsDone, wrote, firstByte time.Time
	var reused bool
	var connections int
	mark := func(at *time.Time) {
		mu.Lock()
		defer mu.Unlock()
		if at.IsZero() {
			*at = time.Now()
		}
	}
	trace := &httptrace.ClientTrace{
		GetConn: func(string) {
			mu.Lock()
			defer mu.Unlock()
			connections++
			if connections == 1 {
				getConn = time.Now()
			}
		},
		GotConn: func(info httptrace.GotConnInfo) {
			mu.Lock()
			defer mu.Unlock()
			gotConn, reused = time.Now(), info.Reused
		},
		DNSStart:     func(httptrace.DNSStartInfo) { mark(&dnsStart) },
		DNSDone:      func(httptrace.DNSDoneInfo) { mark(&dnsDone) },
		ConnectStart: func(string, string) { mark(&tcpStart) },
		ConnectDone: func(_, _ string, err error) {
			if err == nil {
				mark(&tcpDone)
			}
		},
		TLSHandshakeStart: func() { mark(&tlsStart) },
		TLSHandshakeDone:  func(tls.ConnectionState, error) { mark(&tlsDone) },
		WroteRequest: func(info httptrace.WroteRequestInfo) {
			if info.Err == nil {
				mark(&wrote)
			}
		},
		GotFirstResponseByte: func() { mark(&firstByte) },
	}
	resp, err := c.httpCli.Do(req.WithContext(httptrace.WithClientTrace(req.Context(), trace)))
	finished := time.Now()
	result := "succeeded"
	if err != nil || resp.StatusCode >= 400 {
		result = "failed"
	}
	if req.Context().Err() == context.Canceled {
		result = "cancelled"
	}
	attrs := []slog.Attr{slog.String("relay_step", "transfer_create_http"), slog.String("result", result),
		slog.String("http_attempt", attempt), durationAttr("duration_us", finished.Sub(started))}
	if resp != nil {
		attrs = append(attrs, slog.String("http_status", strconv.Itoa(resp.StatusCode)))
	}
	if ray := c.responseRay(resp); ray != "" {
		attrs = append(attrs, slog.String("relay_ray", ray))
	}
	mu.Lock()
	if connections > 0 {
		attrs = append(attrs, slog.String("connection_count", strconv.Itoa(connections)))
	}
	// Redirects and transparent retries can reuse the trace hooks. Retain
	// attempt wall time without mixing phases from different connections.
	if connections == 1 {
		if !gotConn.IsZero() {
			attrs = append(attrs, slog.String("connection_reused", strconv.FormatBool(reused)))
		}
		if reused {
			// A speculative dial may run while this request selects an idle connection.
			dnsStart, tcpStart, tlsStart = time.Time{}, time.Time{}, time.Time{}
		}
		for _, phase := range []struct {
			key        string
			start, end time.Time
		}{
			{"before_get_conn_us", started, getConn},
			{"get_conn_us", getConn, gotConn},
			{"dns_us", dnsStart, dnsDone},
			{"tcp_us", tcpStart, tcpDone},
			{"tls_us", tlsStart, tlsDone},
			{"request_write_us", gotConn, wrote},
			{"response_wait_us", wrote, firstByte},
			{"response_headers_us", firstByte, finished},
		} {
			if !phase.start.IsZero() && !phase.end.IsZero() && !phase.end.Before(phase.start) {
				attrs = append(attrs, durationAttr(phase.key, phase.end.Sub(phase.start)))
			}
		}
	}
	mu.Unlock()
	c.logger.LogAttrs(req.Context(), slog.LevelDebug, "sync.relay_send", attrs...)
	return resp, err
}
