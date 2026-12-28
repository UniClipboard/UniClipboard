package e2e

import (
	"bytes"
	"context"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"time"

	"github.com/rogpeppe/go-internal/testscript"

	"github.com/uniclipboard/unic/internal/clip"
	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/internal/testboard"
)

func generatePhoto(ts *testscript.TestScript, path, kind string) {
	data := makePNG()
	switch kind {
	case "truncated-png":
		data = data[:len(data)-12]
	case "oversized-png":
		binary.BigEndian.PutUint32(data[16:], 1<<24)
		binary.BigEndian.PutUint32(data[29:], crc32.ChecksumIEEE(data[12:29]))
	default:
		im, err := png.Decode(bytes.NewReader(data))
		ts.Check(err)
		var buf bytes.Buffer
		ts.Check(jpeg.Encode(&buf, im, nil))
		// Two valid JPEGs of identical length with different comments.
		marker := byte(0)
		if kind == "jpeg-alternate" {
			marker = 1
		}
		data = append([]byte{0xff, 0xd8, 0xff, 0xfe, 0, 3, marker}, buf.Bytes()[2:]...)
	}
	ts.Check(os.WriteFile(path, data, 0o600))
}

// Drive the same local service operation as the desktop button. Read the
// receiver's board independently of the service response.
func cmdCopyImage(ts *testscript.TestScript, neg bool, args []string) {
	if len(args) != 2 && !neg || len(args) != 1 && neg {
		ts.Fatalf("usage: copy-image node original or ! copy-image node")
	}
	n := stateOf(ts).node(ts, args[0])
	client := api.NewClient(n.sock)
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	page, err := client.ListHistory(ctx, "", "")
	ts.Check(err)
	if len(page.Items) == 0 || page.Items[0].Kind != "files" {
		ts.Fatalf("expected a file history record")
	}
	board := testboard.Dir(filepath.Join(n.home, "board"))
	before, err := board.Read()
	ts.Check(err)
	copyErr := client.CopyHistoryImage(ctx, page.Items[0].ID)
	after, err := board.Read()
	ts.Check(err)
	if neg {
		if copyErr == nil || !reflect.DeepEqual(after, before) {
			ts.Fatalf("invalid file image must fail without changing the clipboard")
		}
		return
	}
	ts.Check(copyErr)
	if len(after.Files) != 0 || len(after.Parts) != 1 || after.Parts[0].Format != clip.PNG {
		ts.Fatalf("copy succeeded without an image-only clipboard")
	}
	got, err := png.Decode(bytes.NewReader(after.Parts[0].Data))
	ts.Check(err)
	want, _, err := image.Decode(bytes.NewReader([]byte(ts.ReadFile(args[1]))))
	ts.Check(err)
	if got.Bounds() != want.Bounds() {
		ts.Fatalf("copied image dimensions changed")
	}
	for y := range want.Bounds().Dy() {
		for x := range want.Bounds().Dx() {
			if color.NRGBAModel.Convert(got.At(x, y)) != color.NRGBAModel.Convert(want.At(x, y)) {
				ts.Fatalf("copied image pixels differ at %d, %d", x, y)
			}
		}
	}
}
