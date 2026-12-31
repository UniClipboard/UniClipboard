package relayclient_test

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/uniclipboard/unic/internal/relayclient"
	"github.com/uniclipboard/unic/internal/relaycrypto"
)

func BenchmarkDownloadGrantedChunk(b *testing.B) {
	for _, size := range []int{1024, 1<<20 + relaycrypto.GCMTagSize, relaycrypto.MaxChunkSize + relaycrypto.GCMTagSize} {
		b.Run(strconv.Itoa(size), func(b *testing.B) {
			body := bytes.Repeat([]byte{0x5c}, size)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Length", strconv.Itoa(size))
				_, _ = w.Write(body)
			}))
			defer server.Close()
			c, err := relayclient.New(relayclient.Config{BaseURL: server.URL, StorageClient: server.Client()})
			if err != nil {
				b.Fatal(err)
			}
			grant := relayclient.PresignedDownload{
				Method: http.MethodGet, URL: server.URL, Size: int64(size), ExpiresAtMs: time.Now().Add(time.Hour).UnixMilli(),
			}
			b.SetBytes(grant.Size)
			b.ReportAllocs()
			for b.Loop() {
				got, err := c.DownloadGrantedChunk(b.Context(), &grant, grant.Size)
				if err != nil || !bytes.Equal(got, body) {
					b.Fatalf("download failed or content differed: %v", err)
				}
			}
		})
	}
}
