package server

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/uniclipboard/unic/internal/clip"
)

func TestSubmissionDecoder(t *testing.T) {
	for _, suffix := range []string{"", strings.Repeat(" ", 65536)} {
		for _, tc := range []struct {
			body  string
			valid bool
		}{
			{`{"request_id":"abc","device_ids":[]}`, true},
			{`{"request_id":"abc","device_ids":[]} {}`, true},
			{`{"request_id":"abc","unknown":false}`, false},
			{`{"snapshot":{"unknown":false}}`, false},
			{`{"request_id":`, false},
		} {
			req := httptest.NewRequest("POST", "/v1/submissions", strings.NewReader(tc.body+suffix))
			var out SubmitInput
			err := decodeSubmission(httptest.NewRecorder(), req, &out)
			if (err == nil) != tc.valid || tc.valid && (out.RequestID != "abc" || out.DeviceIDs == nil || len(out.DeviceIDs) != 0) {
				t.Fatalf("invalid result for %s with %d padding bytes: %v", tc.body, len(suffix), err)
			}
		}
	}
}

func BenchmarkSubmissionJSON(b *testing.B) {
	var in SubmitInput
	in.Snapshot.Parts = []clip.Part{{Format: clip.PNG, Data: make([]byte, 7<<20)}}
	body, err := json.Marshal(in)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		r := httptest.NewRequest("POST", "/v1/submissions", bytes.NewReader(body))
		var out SubmitInput
		if err := decodeSubmission(httptest.NewRecorder(), r, &out); err != nil {
			b.Fatal(err)
		}
		if len(out.Snapshot.Parts) != 1 || len(out.Snapshot.Parts[0].Data) != 7<<20 {
			b.Fatal("missing image")
		}
	}
}
