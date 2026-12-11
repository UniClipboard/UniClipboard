package relayclient

import (
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/uniclipboard/unic/internal/relaycrypto"
)

func TestPublishSharedTransferReconcilesPartialResults(t *testing.T) {
	for _, tc := range []struct {
		name      string
		published int32
		calls     int32
		delivered []string
	}{
		{name: "converges_after_multiple_uncertain_responses", published: 4, calls: 4, delivered: []string{"ready", "delayed"}},
		{name: "keeps_confirmed_results_when_retries_end", calls: 6, delivered: []string{"ready"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var calls atomic.Int32
			anchor := SharedDelivery{
				MailboxID: "mailbox", DeliveryToken: "test-token",
				Envelope: relaycrypto.Envelope{TransferID: "0123456789abcdef0123456789abcdef"},
			}
			path := sharedTransfersPath(anchor.MailboxID) + "/" + anchor.Envelope.TransferID + "/publish"
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw, err := io.ReadAll(r.Body)
				if err != nil || r.Method != http.MethodPost || r.URL.Path != path ||
					r.Header.Get("Authorization") != "Bearer test-token" || string(raw) != `{"exclude":["cancelled"]}` {
					t.Error("publish request changed on retry")
				}
				switch calls.Add(1) {
				case tc.published:
					_, _ = io.WriteString(w, `{"delivered":["ready","delayed"],"rejected":{"full":"mailbox_full"}}`)
				case 1:
					w.WriteHeader(http.StatusServiceUnavailable)
					_, _ = io.WriteString(w, `{"error":"shared_publish_pending","delivered":["ready"],"rejected":{"full":"mailbox_full"}}`)
				default:
					w.WriteHeader(http.StatusServiceUnavailable)
				}
			}))
			t.Cleanup(srv.Close)
			cli, err := New(Config{BaseURL: srv.URL, AllowLoopbackStorage: true})
			if err != nil {
				t.Fatal(err)
			}
			result, err := cli.PublishSharedTransfer(t.Context(), anchor, []string{"cancelled"})
			if calls.Load() != tc.calls || (err == nil) != (tc.published > 0) {
				t.Fatalf("publish tried %d times and returned %v", calls.Load(), err)
			}
			if !slices.Equal(result.Delivered, tc.delivered) || result.Rejected["full"] != "mailbox_full" {
				t.Fatalf("wrong confirmed outcomes: %#v", result)
			}
		})
	}
}
