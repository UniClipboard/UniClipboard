//go:build !unic_client

package observability

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"sync"
	"time"

	"github.com/posthog/posthog-go"
)

func computeExceptionFingerprint(r ExceptionReport) string {
	if r.Fingerprint != "" {
		return r.Fingerprint
	}
	topFrame := ""
	for _, frame := range slices.Backward(r.Frames) {
		if frame.InApp {
			topFrame = fmt.Sprintf("%s@%s:%d", frame.Function, frame.Filename, frame.LineNo)
			break
		}
	}
	if topFrame == "" && len(r.Frames) > 0 {
		last := r.Frames[len(r.Frames)-1]
		topFrame = fmt.Sprintf("%s@%s:%d", last.Function, last.Filename, last.LineNo)
	}
	sum := sha256.Sum256([]byte(r.Product + "|" + r.ProcessRole + "|" + r.Type + "|" + r.Value + "|" + topFrame))
	return hex.EncodeToString(sum[:12])
}

type exceptionLimiter struct {
	mu          sync.Mutex
	cooldown    time.Duration
	hourlyCap   int
	recentTimes []time.Time
	lastByFP    map[string]time.Time
}

func newExceptionLimiter(cooldown time.Duration, hourlyCap int) *exceptionLimiter {
	if cooldown <= 0 {
		cooldown = defaultExceptionCooldown
	}
	if hourlyCap <= 0 {
		hourlyCap = defaultExceptionHourlyCap
	}
	return &exceptionLimiter{
		cooldown:  cooldown,
		hourlyCap: hourlyCap,
		lastByFP:  make(map[string]time.Time),
	}
}

func (l *exceptionLimiter) allow(fp string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	cutoff := now.Add(-time.Hour)
	kept := l.recentTimes[:0]
	for _, ts := range l.recentTimes {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	l.recentTimes = kept
	if len(l.recentTimes) >= l.hourlyCap {
		return false
	}
	if prev, ok := l.lastByFP[fp]; ok && now.Sub(prev) < l.cooldown {
		return false
	}
	if len(l.lastByFP) >= maxTrackedFingerprints {
		var oldestKey string
		var oldestTime time.Time
		for k, v := range l.lastByFP {
			if oldestKey == "" || v.Before(oldestTime) {
				oldestKey, oldestTime = k, v
			}
		}
		delete(l.lastByFP, oldestKey)
	}
	l.lastByFP[fp] = now
	l.recentTimes = append(l.recentTimes, now)
	return true
}

// RecordException validates, sanitizes, rate-limits, and enqueues an exception
// onto the existing PostHog analytics channel. No file or network I/O runs on
// the caller goroutine.
func (c *Controller) RecordException(report ExceptionReport) error {
	c.mu.Lock()
	closed := c.closed
	g := c.analytics
	c.mu.Unlock()
	if closed {
		return errors.New("unavailable")
	}
	if g == nil {
		return nil
	}
	r := SanitizeExceptionReport(report)
	if r.Product == "" {
		r.Product = g.defaultProduct
		if r.Product == "" {
			r.Product = "cli"
		}
	}
	if r.ProcessRole == "" {
		if c.opts.ServiceName == "unic-mobile" {
			r.ProcessRole = "mobile"
		} else {
			r.ProcessRole = "unicd"
		}
	}
	now := time.Now().UTC()
	if c.opts.Now != nil {
		now = c.opts.Now().UTC()
	}
	fp := computeExceptionFingerprint(r)
	if !g.excLimiter.allow(fp, now) {
		c.drop(3, 0, 1)
		return nil
	}
	g.enqueueException(r, now)
	return nil
}

// RecoverAndReport converts a recover() value into a sanitized exception report.
func (c *Controller) RecoverAndReport(product, role string, recovered any) {
	if c == nil || recovered == nil {
		return
	}
	_ = c.RecordException(BuildPanicReport(product, role, recovered, 1))
}

func (g *analyticsGeneration) enqueueException(r ExceptionReport, now time.Time) {
	c := g.c
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.active {
		return
	}
	for {
		n := g.pending.Load()
		if n >= 1024 {
			c.drop(3, 0, 1)
			return
		}
		if g.pending.CompareAndSwap(n, n+1) {
			break
		}
	}
	ts := r.Timestamp
	if ts.IsZero() {
		ts = now
	}
	props := posthog.Properties{
		"schema_version":          1,
		"product":                 r.Product,
		"product_version":         safeVersion(c.opts.Version),
		"os":                      runtime.GOOS,
		"arch":                    runtime.GOARCH,
		"$process_person_profile": false,
		"$geoip_disable":          true,
	}
	if r.ProcessRole != "" {
		props["process_role"] = r.ProcessRole
	}
	if r.Code != "" {
		props["code"] = r.Code
	}
	item := posthog.ExceptionItem{
		Type:  r.Type,
		Value: r.Value,
		Mechanism: &posthog.ExceptionMechanism{
			Handled:   new(r.Handled),
			Synthetic: new(false),
		},
	}
	if len(r.Frames) > 0 {
		frames := make([]posthog.StackFrame, 0, len(r.Frames))
		for _, f := range r.Frames {
			frames = append(frames, posthog.StackFrame{
				Filename:       f.Filename,
				LineNo:         f.LineNo,
				Function:       f.Function,
				InApp:          f.InApp,
				Platform:       f.Platform,
				Lang:           f.Lang,
				ClientResolved: f.Platform == "go",
			})
		}
		item.Stacktrace = &posthog.ExceptionStacktrace{
			Type:   "raw",
			Frames: frames,
		}
	}
	exc := posthog.Exception{
		DistinctId:    g.identity,
		Timestamp:     ts,
		Properties:    props,
		DisableGeoIP:  true,
		ExceptionList: []posthog.ExceptionItem{item},
	}
	if r.Fingerprint != "" {
		fp := r.Fingerprint
		exc.ExceptionFingerprint = &fp
	}
	if err := g.client.Enqueue(exc); err != nil {
		g.pending.Add(-1)
		c.drop(3, 0, 1)
	}
}

func filterExceptionBatchEvent(raw json.RawMessage, identity string) (json.RawMessage, error) {
	var ev map[string]any
	if err := json.Unmarshal(raw, &ev); err != nil {
		return nil, errors.New("invalid exception event")
	}
	props, ok := ev["properties"].(map[string]any)
	if !ok {
		return nil, errors.New("missing exception properties")
	}
	cleanProps := map[string]any{
		"distinct_id":             identity,
		"$process_person_profile": false,
		"$geoip_disable":          true,
	}
	for _, key := range []string{"schema_version", "product", "product_version", "os", "arch", "process_role", "code"} {
		if v, exists := props[key]; exists {
			cleanProps[key] = v
		}
	}
	if fp, ok := props["$exception_fingerprint"].(string); ok && validFingerprint(fp) {
		cleanProps["$exception_fingerprint"] = fp
	}
	rawList, ok := props["$exception_list"]
	if !ok {
		return nil, errors.New("missing exception_list")
	}
	listBytes, err := json.Marshal(rawList)
	if err != nil {
		return nil, errors.New("invalid exception_list")
	}
	var items []posthog.ExceptionItem
	if err := json.Unmarshal(listBytes, &items); err != nil || len(items) == 0 || len(items) > 4 {
		return nil, errors.New("invalid exception_list")
	}
	for i := range items {
		items[i].Type = SanitizeExceptionType(items[i].Type)
		items[i].Value = SanitizeExceptionValue(items[i].Value)
		if items[i].Stacktrace != nil {
			if len(items[i].Stacktrace.Frames) > MaxExceptionFrames {
				items[i].Stacktrace.Frames = items[i].Stacktrace.Frames[len(items[i].Stacktrace.Frames)-MaxExceptionFrames:]
			}
			for j := range items[i].Stacktrace.Frames {
				f := &items[i].Stacktrace.Frames[j]
				f.Filename = SanitizeExceptionFilename(f.Filename)
				f.Function = SanitizeExceptionFunction(f.Function)
				f.Platform = sanitizePlatform(f.Platform)
				f.Lang = sanitizeLang(f.Lang)
				f.InstructionAddr = ""
				f.SymbolAddr = ""
				f.ImageAddr = ""
			}
		}
	}
	cleanProps["$exception_list"] = items

	out := map[string]any{
		"event":       "$exception",
		"distinct_id": identity,
		"properties":  cleanProps,
	}
	for _, key := range []string{"type", "uuid", "timestamp"} {
		if v, exists := ev[key]; exists {
			out[key] = v
		}
	}
	encoded, err := json.Marshal(out)
	if err != nil || len(encoded) > MaxExceptionPayloadBytes {
		return nil, errors.New("oversize exception event")
	}
	return encoded, nil
}
