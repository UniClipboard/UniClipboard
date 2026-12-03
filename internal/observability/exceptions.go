package observability

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/posthog/posthog-go"
)

const (
	MaxExceptionFrames       = 32
	MaxExceptionPayloadBytes = 16 << 10 // 16 KiB

	defaultExceptionCooldown  = 10 * time.Minute
	defaultExceptionHourlyCap = 20
	maxTrackedFingerprints    = 256
)

var (
	exceptionTypePattern        = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,64}$`)
	exceptionFingerprintPattern = regexp.MustCompile(`^[A-Za-z0-9._:/-]{1,128}$`)
)

// ExceptionFrame is a sanitized stack frame attached to an ExceptionReport.
type ExceptionFrame struct {
	Function string `json:"function"`
	Filename string `json:"filename,omitempty"`
	LineNo   int    `json:"lineno,omitempty"`
	ColNo    int    `json:"colno,omitempty"`
	Module   string `json:"module,omitempty"`
	InApp    bool   `json:"in_app,omitempty"`
	Platform string `json:"platform,omitempty"`
	Lang     string `json:"lang,omitempty"`
}

// ExceptionReport is a bounded, host-facing exception payload.
// All free-text fields are sanitized before storage or export.
type ExceptionReport struct {
	Product     string           `json:"product,omitempty"`
	ProcessRole string           `json:"process_role,omitempty"`
	Type        string           `json:"type"`
	Value       string           `json:"value,omitempty"`
	Code        string           `json:"code,omitempty"`
	Handled     bool             `json:"handled"`
	Fingerprint string           `json:"fingerprint,omitempty"`
	Frames      []ExceptionFrame `json:"frames,omitempty"`
	Timestamp   time.Time        `json:"timestamp,omitempty"`
}

var safeRuntimeValuePrefixes = []struct {
	prefix    string
	canonical string
}{
	{"runtime error: invalid memory address or nil pointer dereference", "runtime error: invalid memory address or nil pointer dereference"},
	{"runtime error: index out of range", "runtime error: index out of range"},
	{"runtime error: slice bounds out of range", "runtime error: slice bounds out of range"},
	{"runtime error: integer divide by zero", "runtime error: integer divide by zero"},
	{"runtime error: makeslice:", "runtime error: makeslice out of range"},
	{"runtime error: hash of unhashable type", "runtime error: hash of unhashable type"},
	{"runtime error: comparing uncomparable type", "runtime error: comparing uncomparable type"},
	{"runtime error: growslice:", "runtime error: growslice overflow"},
	{"interface conversion:", "interface conversion error"},
	{"send on closed channel", "send on closed channel"},
	{"close of closed channel", "close of closed channel"},
	{"sync: unlock of unlocked mutex", "sync: unlock of unlocked mutex"},
	{"sync: unlock of unlocked RWMutex", "sync: unlock of unlocked RWMutex"},
	{"sync: negative WaitGroup counter", "sync: negative WaitGroup counter"},
	{"fatal error: concurrent map", "fatal error: concurrent map access"},
	{"fatal error: all goroutines are asleep", "fatal error: deadlock"},
	{"fatal error: stack overflow", "fatal error: stack overflow"},
	{"fatal error: runtime: out of memory", "fatal error: out of memory"},
	{"fatal error: unexpected signal during runtime execution", "fatal error: unexpected signal"},
	{"SIGSEGV:", "SIGSEGV"},
	{"SIGBUS:", "SIGBUS"},
	{"SIGABRT:", "SIGABRT"},
}

// ValidProcessRole reports whether role is an allowlisted process role.
func ValidProcessRole(role string) bool {
	switch role {
	case "", "unicd", "cli", "gui", "tray", "quick_panel", "update", "mobile", "mobile_js", "ios_metrickit":
		return true
	default:
		return false
	}
}

// SanitizeExceptionType normalizes an exception type to a bounded safe token.
func SanitizeExceptionType(raw string) string {
	s := strings.TrimSpace(raw)
	if exceptionTypePattern.MatchString(s) {
		return s
	}
	return "UnknownException"
}

// SanitizeExceptionValue maps raw panic/error strings to safe allowlisted
// canonical values or "redacted" so clipboard/path/identity text never leaks.
func SanitizeExceptionValue(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if validCode(s) {
		return s
	}
	for _, entry := range safeRuntimeValuePrefixes {
		if strings.HasPrefix(s, entry.prefix) {
			return entry.canonical
		}
	}
	return "redacted"
}

// SanitizeExceptionFilename strips local filesystem prefixes while preserving
// module-relative or source-relative paths.
func SanitizeExceptionFilename(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if idx := strings.IndexAny(s, "?#\r\n\t"); idx >= 0 {
		s = s[:idx]
	}
	s = strings.ReplaceAll(s, "\\", "/")
	if idx := strings.Index(s, "github.com/uniclipboard/unic/"); idx >= 0 {
		s = s[idx:]
	} else if idx := strings.Index(s, "/pkg/mod/"); idx >= 0 {
		s = s[idx+len("/pkg/mod/"):]
	} else if isLocalAbsolutePath(s) {
		if idx := strings.Index(s, "/src/"); idx >= 0 {
			s = s[idx+1:]
		} else if idx := strings.Index(s, "/app/"); idx >= 0 {
			s = s[idx+1:]
		} else {
			s = path.Base(s)
		}
	}
	s = stripControlChars(s)
	if len(s) > 160 {
		s = s[len(s)-160:]
	}
	return s
}

func isLocalAbsolutePath(s string) bool {
	if strings.HasPrefix(s, "/") {
		return true
	}
	return len(s) >= 3 && ((s[0] >= 'A' && s[0] <= 'Z') || (s[0] >= 'a' && s[0] <= 'z')) && s[1] == ':' && s[2] == '/'
}

// SanitizeExceptionFunction truncates and strips control characters from a function name.
func SanitizeExceptionFunction(raw string) string {
	s := stripControlChars(strings.TrimSpace(raw))
	if len(s) > 160 {
		s = s[:160]
	}
	return s
}

func stripControlChars(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s)
}

func sanitizePlatform(p string) string {
	switch p {
	case "go", "javascript", "cocoa", "custom":
		return p
	default:
		return "custom"
	}
}

func sanitizeLang(l string) string {
	switch l {
	case "go", "javascript", "swift", "kotlin":
		return l
	default:
		return ""
	}
}

// NormalizeExceptionFrames sanitizes and bounds stack frames (max 32).
// Frames are expected in canonical bottom-up order (oldest caller first, crash site last).
func NormalizeExceptionFrames(frames []ExceptionFrame) []ExceptionFrame {
	if len(frames) == 0 {
		return nil
	}
	if len(frames) > MaxExceptionFrames {
		// Retain the deepest frames (crash site is at the end in bottom-up order).
		frames = frames[len(frames)-MaxExceptionFrames:]
	}
	out := make([]ExceptionFrame, 0, len(frames))
	for _, f := range frames {
		fn := SanitizeExceptionFunction(f.Function)
		file := SanitizeExceptionFilename(f.Filename)
		if fn == "" && file == "" {
			continue
		}
		if fn == "" {
			fn = "<unknown>"
		}
		line := f.LineNo
		if line < 0 {
			line = 0
		}
		col := f.ColNo
		if col < 0 {
			col = 0
		}
		mod := SanitizeExceptionFunction(f.Module)
		if len(mod) > 96 {
			mod = mod[:96]
		}
		inApp := f.InApp
		if !inApp && (strings.HasPrefix(file, "github.com/uniclipboard/unic/") || strings.HasPrefix(fn, "github.com/uniclipboard/unic/")) {
			inApp = true
		}
		out = append(out, ExceptionFrame{
			Function: fn,
			Filename: file,
			LineNo:   line,
			ColNo:    col,
			Module:   mod,
			InApp:    inApp,
			Platform: sanitizePlatform(f.Platform),
			Lang:     sanitizeLang(f.Lang),
		})
	}
	return out
}

// SanitizeExceptionReport normalizes all fields of an ExceptionReport.
func SanitizeExceptionReport(r ExceptionReport) ExceptionReport {
	out := ExceptionReport{
		Type:    SanitizeExceptionType(r.Type),
		Value:   SanitizeExceptionValue(r.Value),
		Handled: r.Handled,
		Frames:  NormalizeExceptionFrames(r.Frames),
	}
	if r.Product != "" {
		out.Product = normalizeProduct(r.Product)
	}
	if ValidProcessRole(r.ProcessRole) {
		out.ProcessRole = r.ProcessRole
	}
	if r.Code != "" && validCode(r.Code) {
		out.Code = r.Code
	}
	if r.Fingerprint != "" && exceptionFingerprintPattern.MatchString(r.Fingerprint) {
		out.Fingerprint = r.Fingerprint
	}
	if !r.Timestamp.IsZero() {
		out.Timestamp = r.Timestamp.UTC()
	}
	return out
}

// CaptureGoStack captures and sanitizes the current Go call stack in canonical
// bottom-up order (oldest caller first, crash site last).
func CaptureGoStack(skip int) []ExceptionFrame {
	pcs := make([]uintptr, MaxExceptionFrames+8)
	n := runtime.Callers(skip+2, pcs)
	if n == 0 {
		return nil
	}
	it := runtime.CallersFrames(pcs[:n])
	var topDown []ExceptionFrame
	for {
		f, more := it.Next()
		if f.Function != "" || f.File != "" {
			file := SanitizeExceptionFilename(f.File)
			fn := SanitizeExceptionFunction(f.Function)
			inApp := strings.HasPrefix(file, "github.com/uniclipboard/unic/") || strings.HasPrefix(fn, "github.com/uniclipboard/unic/")
			topDown = append(topDown, ExceptionFrame{
				Function: fn,
				Filename: file,
				LineNo:   f.Line,
				InApp:    inApp,
				Platform: "go",
				Lang:     "go",
			})
		}
		if !more || len(topDown) >= MaxExceptionFrames {
			break
		}
	}
	// Reverse to canonical bottom-up order expected by PostHog.
	for i, j := 0, len(topDown)-1; i < j; i, j = i+1, j-1 {
		topDown[i], topDown[j] = topDown[j], topDown[i]
	}
	return topDown
}

// BuildPanicReport builds a sanitized ExceptionReport from a recover() value.
func BuildPanicReport(product, role string, recovered any, skip int) ExceptionReport {
	rawVal := ""
	switch v := recovered.(type) {
	case error:
		if v != nil {
			rawVal = v.Error()
		}
	case string:
		rawVal = v
	default:
		if v != nil {
			rawVal = fmt.Sprintf("%T", v)
		}
	}
	return SanitizeExceptionReport(ExceptionReport{
		Product:     product,
		ProcessRole: role,
		Type:        "runtime.Panic",
		Value:       rawVal,
		Handled:     true,
		Frames:      CaptureGoStack(skip + 1),
	})
}

func computeExceptionFingerprint(r ExceptionReport) string {
	if r.Fingerprint != "" {
		return r.Fingerprint
	}
	topFrame := ""
	for i := len(r.Frames) - 1; i >= 0; i-- {
		if r.Frames[i].InApp {
			topFrame = fmt.Sprintf("%s@%s:%d", r.Frames[i].Function, r.Frames[i].Filename, r.Frames[i].LineNo)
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
			Handled:   posthog.Ptr(r.Handled),
			Synthetic: posthog.Ptr(false),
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
	if fp, ok := props["$exception_fingerprint"].(string); ok && exceptionFingerprintPattern.MatchString(fp) {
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
