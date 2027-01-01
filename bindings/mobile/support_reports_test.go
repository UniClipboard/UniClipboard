package mobile

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/uniclipboard/unic/internal/logarchive"
	"github.com/uniclipboard/unic/internal/supportreports"
)

type reportTransport func(*http.Request) (*http.Response, error)

func (f reportTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func readReportResult[T any](t *testing.T, call func() (string, error)) T {
	t.Helper()
	var result T
	raw, err := call()
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal([]byte(raw), &result); err != nil {
		t.Fatal(err)
	}
	return result
}

// DR01–DR03: verify the mobile binding over the owner protocol with telemetry
// off. Lose the POST response after publication and the first DELETE response.
func TestSupportReportRecoverAndDelete(t *testing.T) {
	for _, platform := range []string{"ios", "android", "harmonyos"} {
		t.Run(platform, func(t *testing.T) { exerciseReportRecovery(t, platform) })
	}
}

func exerciseReportRecovery(t *testing.T, platform string) {
	logs, owner := t.TempDir(), t.TempDir()
	d := newMobileDiagnostics(logs)
	t.Cleanup(func() { d.close(t.Context()) })
	engine := &Engine{diagnostics: d}
	if d.controller.Telemetry().Configured {
		t.Fatal("fixture must have telemetry off")
	}
	d.appendLog([]byte(fmt.Sprintf(
		`{"time":%q,"level":"INFO","msg":"engine.started","clipboard":"synthetic-private-value"}`+"\n",
		time.Now().Add(-time.Minute).UTC().Format(time.RFC3339Nano),
	)))
	const reportID = "UR-7K3M-4F6T-X9Q2-W8DP"
	created := time.Now().UTC().Truncate(time.Second)
	receipt := fmt.Sprintf(`{"reportId":%q,"receivedAt":%q,"expiresAt":%q}`,
		reportID, created.Format(time.RFC3339), created.Add(7*24*time.Hour).Format(time.RFC3339))
	var requests []string
	var authorization string
	transport := reportTransport(func(r *http.Request) (*http.Response, error) {
		requests = append(requests, r.Method)
		if r.URL.String() != "https://reports.uniclipboard.app/v1/reports" || r.Header.Get("Cookie") != "" {
			t.Fatal("unexpected report destination or cookies")
		}
		var status int
		var body string
		switch r.Method {
		case http.MethodPost:
			authorization = r.Header.Get("Authorization")
			files, err := os.ReadDir(filepath.Join(owner, "support-reports"))
			if err != nil || len(files) != 1 {
				t.Fatal("owner credential must be durable before upload")
			}
			raw, err := io.ReadAll(r.Body)
			var payload struct {
				Platform, Source, Version string
				Build                     int
				Partial                   bool
				Events                    []map[string]any
			}
			if err != nil || json.Unmarshal(raw, &payload) != nil ||
				payload.Platform != platform || payload.Source != "memory" || !payload.Partial ||
				payload.Version != "3.10.0" || payload.Build != 273 || len(payload.Events) != 1 ||
				payload.Events[0]["msg"] != "engine.started" || payload.Events[0]["clipboard"] != nil {
				t.Fatal("incorrect filtered mobile payload")
			}
			return nil, errors.New("synthetic lost POST response")
		case http.MethodGet:
			status, body = http.StatusOK, receipt
		case http.MethodDelete:
			if len(requests) == 3 {
				return nil, errors.New("synthetic lost DELETE response")
			}
			status = http.StatusNoContent
		default:
			t.Fatalf("unexpected method %s", r.Method)
		}
		if authorization == "" || authorization != r.Header.Get("Authorization") {
			t.Fatal("operation did not recover the original authorization")
		}
		return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	open := func() *SupportReports {
		app := supportreports.App{Platform: platform, Version: "3.10.0", Build: "273"}
		return &SupportReports{client: supportreports.New(logarchive.Profile(logs).ReadSegments, owner, app, func() (http.RoundTripper, func(), error) {
			return transport, func() {}, nil
		})}
	}
	session := open()
	beforeConfirm := readReportResult[supportReportState](t, func() (string, error) {
		return session.Update(nil, "upload", -1)
	})
	if beforeConfirm.Problem != "expiredPreview" || len(requests) != 0 {
		t.Fatal("upload admitted without a preview")
	}
	preview := readReportResult[supportReportPreview](t, func() (string, error) {
		return session.Prepare(nil, engine)
	})
	if preview.Problem != "" || preview.Count != 1 || !preview.Partial || len(requests) != 0 {
		t.Fatal("local preview should summarize one record with no network request")
	}
	cancel := NewCancelToken()
	cancel.Cancel()
	_ = readReportResult[supportReportState](t, func() (string, error) {
		return session.Update(cancel, "upload", -1)
	})
	if len(requests) != 0 {
		t.Fatal("cancelled confirmation reached the report service")
	}
	update := func(action string, index int) supportReportState {
		t.Helper()
		return readReportResult[supportReportState](t, func() (string, error) {
			return session.Update(nil, action, index)
		})
	}
	result := update("upload", -1)
	if len(requests) != 1 || result.Problem != "unconfirmed" ||
		len(result.Records) != 1 || result.Records[0].ID != "" || result.Records[0].CanRetry {
		t.Fatal("lost response must display only an unconfirmed operation")
	}
	session = open()
	result = readReportResult[supportReportState](t, session.History)
	if len(requests) != 1 || len(result.Records) != 1 || result.Records[0].ID != "" {
		t.Fatal("opening history must reload the pending row without network I/O")
	}
	if result = update("check", 0); result.Problem != "" || len(result.Records) != 1 || result.Records[0].ID != reportID {
		t.Fatal("check failed to recover the confirmed report ID")
	}
	if result = update("delete", 0); result.Problem != "unconfirmed" || len(result.Records) != 1 ||
		!result.Records[0].Deleting || result.Records[0].ID != "" {
		t.Fatal("uncertain deletion must hide the ID and keep the deletion intent")
	}
	session = open()
	result = readReportResult[supportReportState](t, session.History)
	if len(requests) != 3 || len(result.Records) != 1 || !result.Records[0].Deleting {
		t.Fatal("restart did not preserve deletion intent")
	}
	if result = update("delete", 0); result.Problem != "" || len(result.Records) != 0 ||
		strings.Join(requests, " ") != "POST GET DELETE DELETE" {
		t.Fatalf("unexpected owner operations: %v", requests)
	}
	if d.controller.Telemetry().Configured {
		t.Fatal("manual report sharing enabled telemetry")
	}
}
