package relayclient

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/uniclipboard/unic/internal/relaycrypto"
)

func TestCreateTransferDirectFlowAndFallbacks(t *testing.T) {
	ctx := context.Background()
	env := relaycrypto.Envelope{
		TransferID:           "0123456789abcdef0123456789abcdef",
		ChunkSize:            1024,
		TotalChunks:          1,
		TotalCiphertextBytes: 1040,
	}
	ct0 := make([]byte, 1040)

	t.Run("direct_1rtt_and_busy_fallback", func(t *testing.T) {
		var mode atomic.Int32 // 0=direct, 1=busy->presigned
		var directCalls, jsonCalls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set(relaycrypto.DirectCapabilityHeader, strconv.Itoa(relaycrypto.MaxDirectMaxBytes))
			if r.Method == http.MethodGet && r.URL.Path == "/v1/relay/mailboxes/mb1/transfers" {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"transfers":[]}`))
				return
			}
			if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/transfers") {
				ct := r.Header.Get("Content-Type")
				if ct == relaycrypto.DirectContentType {
					directCalls.Add(1)
					raw, _ := io.ReadAll(r.Body)
					gotEnv, gotCT, err := relaycrypto.DecodeSingleFrame(raw)
					if err != nil || gotEnv.TransferID != env.TransferID || len(gotCT) != len(ct0) {
						t.Errorf("invalid direct frame: err=%v tid=%q len=%d", err, gotEnv.TransferID, len(gotCT))
					}
					if mode.Load() == 1 {
						w.Header().Set("Content-Type", "application/json")
						w.WriteHeader(http.StatusTooManyRequests)
						_, _ = w.Write([]byte(`{"error":"upload_busy"}`))
						return
					}
					w.Header().Set("Content-Type", "application/json")
					_ = json.NewEncoder(w).Encode(CreateTransferResponse{
						TransferID: env.TransferID,
						UploadMode: "direct",
					})
					return
				}
				jsonCalls.Add(1)
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(CreateTransferResponse{
					TransferID: env.TransferID,
					UploadMode: "presigned",
					UploadURLs: []ChunkUploadGrant{{Index: 0, Method: http.MethodPut, URL: "https://storage.test/0"}},
				})
				return
			}
			w.WriteHeader(http.StatusNotFound)
		}))
		defer srv.Close()

		cli, err := New(Config{BaseURL: srv.URL, AllowLoopbackStorage: true})
		if err != nil {
			t.Fatal(err)
		}
		// Observe capability header via an origin 200 response.
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/v1/relay/mailboxes/mb1/transfers", http.NoBody)
		resp, err := cli.do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()

		maxB, known := cli.DirectMaxBytes()
		if !known || maxB != relaycrypto.MaxDirectMaxBytes {
			t.Fatalf("DirectMaxBytes = (%d, %v), want (%d, true)", maxB, known, relaycrypto.MaxDirectMaxBytes)
		}

		out, err := cli.CreateTransferDirect(ctx, "mb1", "tok1", env, ct0, nil)
		if err != nil || out.UploadMode != "direct" {
			t.Fatalf("CreateTransferDirect = (%+v, %v), want upload_mode=direct", out, err)
		}
		if directCalls.Load() != 1 || jsonCalls.Load() != 0 {
			t.Fatalf("unexpected call counts: direct=%d json=%d", directCalls.Load(), jsonCalls.Load())
		}

		// 429 upload_busy should fall back to presigned JSON without disabling direct capability.
		mode.Store(1)
		out, err = cli.CreateTransferDirect(ctx, "mb1", "tok1", env, ct0, nil)
		if err != nil || out.UploadMode != "presigned" {
			t.Fatalf("busy fallback = (%+v, %v), want upload_mode=presigned", out, err)
		}
		if directCalls.Load() != 2 || jsonCalls.Load() != 1 {
			t.Fatalf("unexpected fallback call counts: direct=%d json=%d", directCalls.Load(), jsonCalls.Load())
		}
		if maxB, known := cli.DirectMaxBytes(); !known || maxB != relaycrypto.MaxDirectMaxBytes {
			t.Fatalf("busy fallback should keep direct capability enabled, got (%d, %v)", maxB, known)
		}
	})

	t.Run("legacy_415_disables_direct", func(t *testing.T) {
		var jsonCalls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Content-Type") == relaycrypto.DirectContentType {
				w.WriteHeader(http.StatusUnsupportedMediaType)
				return
			}
			jsonCalls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(CreateTransferResponse{
				TransferID: env.TransferID,
				UploadMode: "presigned",
			})
		}))
		defer srv.Close()

		cli, err := New(Config{BaseURL: srv.URL, AllowLoopbackStorage: true})
		if err != nil {
			t.Fatal(err)
		}
		cli.inlineMu.Lock()
		cli.directCap = inlineCapEnabled
		cli.directMax = relaycrypto.MaxDirectMaxBytes
		cli.inlineMu.Unlock()

		out, err := cli.CreateTransferDirect(ctx, "mb1", "tok1", env, ct0, nil)
		if err != nil || out.UploadMode != "presigned" {
			t.Fatalf("legacy fallback = (%+v, %v), want presigned", out, err)
		}
		if jsonCalls.Load() != 1 {
			t.Fatalf("expected 1 JSON fallback call, got %d", jsonCalls.Load())
		}
		if maxB, known := cli.DirectMaxBytes(); !known || maxB != 0 {
			t.Fatalf("expected direct capability disabled after 415, got (%d, %v)", maxB, known)
		}
	})
}
