package servicebench

import (
	"strings"
	"testing"
)

func TestAllocationEvidence(t *testing.T) {
	const first = "BenchmarkReceivePNG-8 4 100 ns/op 11 B/op 2 allocs/op\n"
	const extra = `BenchmarkIndexBlob-8 4 100 ns/op 1 MB/s 10 B/op 2 allocs/op
BenchmarkReadPNGPart/unknown-8 4 100 ns/op 1 MB/s 10 B/op 2 allocs/op
BenchmarkReadPNGPart/exact-8 4 100 ns/op 1 MB/s 10 B/op 2 allocs/op
BenchmarkDownloadGrantedChunk/1024-8 4 100 ns/op 1 MB/s 10 B/op 2 allocs/op
BenchmarkDownloadGrantedChunk/1048592-8 4 100 ns/op 1 MB/s 10 B/op 2 allocs/op
BenchmarkDownloadGrantedChunk/4194320-8 4 100 ns/op 1 MB/s 10 B/op 2 allocs/op
`
	output := strings.Repeat(first+extra+"BenchmarkSubmissionJSON-8 4 100 ns/op 10 B/op 4 allocs/op\nBenchmarkQRImage-8 4 100 ns/op 12 B/op 3 allocs/op\n", 3)
	m, err := allocationMetrics(strings.Replace(output, "11 B/op", "21 B/op", 1))
	if err != nil || len(m) != 18 || m[0].Value != 21 {
		t.Fatalf("%v %v", m, err)
	}
	for _, bad := range []string{output + first, strings.Replace(output, "/exact", "/unknown", 1), strings.Replace(output, "/4194320", "/4194321", 1), strings.TrimPrefix(output, first), strings.Replace(output, "B/op", "KB/op", 1)} {
		if _, err := allocationMetrics(bad); err == nil {
			t.Fatal("accepted invalid evidence")
		}
	}
}
