package receive

import (
	"bytes"
	"testing"

	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/plugin/rpc"
)

func BenchmarkReceivePNG(b *testing.B) {
	data := make([]byte, 7<<20)
	p := rpc.ClipPart{Kind: "representation", MIME: clip.PNG, Size: rpc.U64(len(data))}
	pr := new(pendingRecv)
	b.ReportAllocs()
	for b.Loop() {
		var s clip.Snapshot
		var dir string
		if err := pr.readPart(p, bytes.NewReader(data), &s, &dir); err != nil {
			b.Fatal(err)
		}
		if len(s.Parts) != 1 || len(s.Parts[0].Data) != len(data) {
			b.Fatal("missing image")
		}
	}
}
