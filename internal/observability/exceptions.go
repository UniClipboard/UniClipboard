package observability

import (
	"fmt"
	"path"
	"regexp"
	"runtime"
	"strings"
	"time"
)

const (
	MaxExceptionFrames       = 32
	MaxExceptionPayloadBytes = 16 << 10 // 16 KiB

	defaultExceptionCooldown  = 10 * time.Minute
	defaultExceptionHourlyCap = 20
	maxTrackedFingerprints    = 256
)

var (
	exceptionTypePattern        = regexp.MustCompile(`^[A-Za-z0-9._:-]+$`)
	exceptionFingerprintPattern = regexp.MustCompile(`^[A-Za-z0-9._:/-]+$`)
)

// The allowlists contain only ASCII. Check lengths before matching so the
// regexp program does not need one instruction per allowed repetition.
func validFingerprint(value string) bool {
	return len(value) <= 128 && exceptionFingerprintPattern.MatchString(value)
}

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
	if len(s) <= 64 && exceptionTypePattern.MatchString(s) {
		return s
	}
	return "UnknownException"
}

// SanitizeExceptionValue maps raw panic/error strings to safe allowlisted
// canonical values or "redacted" so clipboard/path/identity text never leaks.
// The transport filters already sanitized reports, so canonical values must survive unchanged.
func SanitizeExceptionValue(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if validCode(s) {
		return s
	}
	for _, entry := range safeRuntimeValuePrefixes {
		if s == entry.canonical || strings.HasPrefix(s, entry.prefix) {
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
	if validFingerprint(r.Fingerprint) {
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

const codes = " invalid_argument invalid_state closed in_use conflict not_found resource_expired unsupported permission_denied sync_disabled suspended no_targets limit_exceeded resource_exhausted unavailable timeout cancelled identity_mismatch protocol_mismatch source_changed incomplete invalid expired rate_limited resync_required internal "

func validCode(v string) bool { return v != "" && strings.Contains(codes, " "+v+" ") }
