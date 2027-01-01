// Command image-capture checks mobile image selection and streamed import
// against a disposable Engine profile. It prints a repeatable JSON receipt.
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"

	"golang.org/x/image/tiff"

	"github.com/uniclipboard/unic/bindings/mobile"
	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
)

func must[T any](value T, err error) T {
	if err != nil {
		panic(err)
	}
	return value
}

func require(ok bool, message string) {
	if !ok {
		panic(message)
	}
}

func encode(value any) string { return string(must(json.Marshal(value))) }

func decode[T any](raw string) T {
	var value T
	if err := json.Unmarshal([]byte(raw), &value); err != nil {
		panic(err)
	}
	return value
}

type stream struct{ *bytes.Reader }

func (s *stream) ReadChunk(maxBytes int) ([]byte, error) {
	data := make([]byte, maxBytes)
	n, err := s.Read(data)
	if n > 0 {
		return data[:n], nil
	}
	return nil, err
}

func (*stream) Close() error { return nil }

type source struct {
	data []byte
	size int64
}

func (s source) Open() (mobile.FileStream, error) { return &stream{bytes.NewReader(s.data)}, nil }
func (s source) Size() int64                      { return s.size }
func (source) Version() string                    { return "fixture" }

func imageBytes(mime string) []byte {
	imageData := image.NewRGBA(image.Rect(0, 0, 2, 2))
	imageData.SetRGBA(0, 0, color.RGBA{R: 255, A: 255})
	var out bytes.Buffer
	switch mime {
	case "image/png":
		if err := png.Encode(&out, imageData); err != nil {
			panic(err)
		}
	case "image/jpeg":
		if err := jpeg.Encode(&out, imageData, nil); err != nil {
			panic(err)
		}
	case "image/tiff":
		if err := tiff.Encode(&out, imageData, nil); err != nil {
			panic(err)
		}
	case "image/gif", "image/webp", "image/heic", "image/heif":
		files := map[string]string{
			"image/gif":  "animation.gif",
			"image/webp": "animation.webp",
			"image/heic": "still.heic",
			"image/heif": "still.heif",
		}
		return must(os.ReadFile(filepath.Join("..", "engine", "testdata", "original-image-v2", files[mime])))
	}
	return out.Bytes()
}

func errorCode(err error) string {
	if err == nil {
		return ""
	}
	var code struct {
		Code string `json:"code"`
	}
	if parseErr := json.Unmarshal([]byte(err.Error()), &code); parseErr != nil {
		panic(parseErr)
	}
	return code.Code
}

// Exercise the same history ticket and file boundary as the two mobile hosts.
// No system clipboard is involved, so close the ticket without claiming a write.
func render(m *mobile.Engine, id, mime, root string) string {
	raw := must(m.BeginApplyHistory(id, "fixture", "1", true))
	ticket := decode[struct {
		Token  string `json:"token"`
		Lease  string `json:"lease_id"`
		Derive bool   `json:"derive_png"`
	}](raw)
	require(ticket.Derive == (mime != "image/png"), "unexpected PNG derivation decision")
	dest := filepath.Join(root, filepath.Base(mime)+".png")
	status := "native"
	if ticket.Derive {
		err := m.DeriveClipboardPNG(raw, dest)
		if mime == "broken-tiff" {
			// The capture fixture has a TIFF signature but no decodable image.
			require(errorCode(err) == "unsupported", "broken TIFF must not produce a PNG")
			_, statErr := os.Stat(dest)
			require(os.IsNotExist(statErr), "failed render published a file")
			status = "unsupported"
		} else {
			if err != nil {
				panic(err)
			}
			data := must(os.ReadFile(dest))
			_ = must(png.Decode(bytes.NewReader(data)))
			sum := sha256.Sum256(data)
			status = hex.EncodeToString(sum[:])
		}
	}
	if err := m.ReportApplyResult(encode(map[string]string{"token": ticket.Token, "outcome": "failed", "error_code": "unavailable"})); err != nil {
		panic(err)
	}
	if err := m.ReleaseContent(ticket.Lease); err != nil {
		panic(err)
	}
	require(m.DeriveClipboardPNG(raw, dest+".expired") != nil, "released ticket allowed export")
	return status
}

func main() {
	root := must(os.MkdirTemp("", "unic-image-capture-"))
	defer func() {
		if err := os.RemoveAll(root); err != nil {
			panic(err)
		}
	}()
	m := must(mobile.NewEngine(encode(map[string]string{"data_dir": filepath.Join(root, "profile")})))
	if err := m.Start(nil); err != nil {
		panic(err)
	}
	defer func() {
		if err := m.Close(nil); err != nil {
			panic(err)
		}
	}()

	decision := decode[struct {
		Action string `json:"action"`
		MIME   string `json:"mime"`
		Rank   int    `json:"rank"`
	}](must(mobile.DecideImageCapture(encode(map[string]any{
		"offers":    []map[string]string{{"token": "public.heic"}, {"token": "public.jpeg"}, {"token": "public.png"}},
		"supported": []string{"image/png", "image/jpeg", "image/tiff"}, "owner_ordered": true,
	}))))
	require(decision.Action == "read_encoded" && decision.MIME == "image/jpeg" && decision.Rank == 1,
		"supported JPEG must follow unsupported HEIC in owner order")
	unsupported := decode[struct {
		Action string `json:"action"`
		Code   string `json:"code"`
	}](must(mobile.DecideImageCapture(encode(map[string]any{
		"offers": []map[string]string{{"token": "image/heic"}}, "supported": []string{"image/png", "image/jpeg", "image/tiff"},
		"bitmap_available": true,
	}))))
	require(unsupported.Action == "reject" && unsupported.Code == "unsupported", "HEIC-only offer must not become PNG")

	if err := m.UpdateHostCapabilities(encode(engineapi.HostCapabilities{
		Apply: engineapi.AbilityAvailable, Observe: engineapi.AbilityAvailable,
		WriteFormats: []string{"image/png"}, ReadFormats: []string{"image/png"},
	})); err != nil {
		panic(err)
	}
	_ = must(m.ObserveClipboard(`{"epoch":"fixture","sequence":"1","mode":"baseline"}`))
	renders := map[string]string{}
	hashes := map[string]string{}
	for _, key := range []string{"image/png", "image/jpeg", "image/tiff", "image/gif", "image/webp", "image/heic", "image/heif", "broken-tiff"} {
		mime := key
		var original []byte
		if key == "broken-tiff" {
			mime = "image/tiff"
			original = []byte{'I', 'I', 42, 0, 8, 0, 0, 0, 0, 0}
		} else {
			original = imageBytes(mime)
		}
		length := int64(len(original))
		if mime == "image/jpeg" {
			length = -1 // unknown provider length
		}
		handle := decode[engineapi.ContentHandle](must(m.ImportRepresentationSource(mime, "fixture-"+key, 0, source{original, length})))
		require(len(handle.Content.Parts) == 1 && handle.Content.Parts[0].Kind == engineapi.PartRepresentation &&
			handle.Content.Parts[0].MIME == mime, "source must remain an image representation")
		result := decode[engine.SubmissionResult](must(m.CommitContent(nil, encode(map[string]any{
			"request_id": "image-" + key, "lease_id": handle.LeaseID, "local_only": true,
		}))))
		require(result.HistoryID != "", "image must enter history")
		if err := m.ReleaseContent(string(handle.LeaseID)); err != nil {
			panic(err)
		}
		item := decode[engineapi.HistoryItem](must(m.GetHistoryItem(string(result.HistoryID))))
		require(item.Kind == engineapi.HistoryImage, "image history kind changed")
		renders[key] = render(m, string(result.HistoryID), key, root)
		path := filepath.Join(root, "export-"+filepath.Base(key))
		_, err := m.ExportHistoryPartToFile(string(result.HistoryID), "image/", path)
		if err != nil {
			panic(err)
		}
		exported := must(os.ReadFile(path))
		require(bytes.Equal(original, exported), "encoded image bytes changed")
		hash := sha256.Sum256(exported)
		hashes[key] = hex.EncodeToString(hash[:])
	}
	bad := imageBytes("image/png")
	_, err := m.ImportRepresentationSource("image/jpeg", "bad", 0, source{bad, int64(len(bad))})
	require(errorCode(err) == "invalid_argument", "MIME mismatch must be invalid_argument")
	_, err = m.ImportRepresentationSource("image/png", "over", 32, source{bad, -1})
	require(errorCode(err) == "limit_exceeded", "unknown-length stream must stop at host limit")
	_, err = m.ImportRepresentationSource("image/heic", "invalid", 0, source{[]byte("fake"), 4})
	require(errorCode(err) == "invalid_argument", "invalid HEIC container must be rejected")

	output := struct {
		FileCopy     map[string]string `json:"file_copy"`
		Rendering    map[string]string `json:"clipboard_png_sha256_or_status"`
		Selection    string            `json:"selection"`
		Kind         string            `json:"kind"`
		Hashes       map[string]string `json:"sha256"`
		WrongMIME    string            `json:"wrong_mime"`
		UnknownLimit string            `json:"unknown_length_limit"`
		HEICDecision string            `json:"heic_only_with_legacy_host_formats"`
		InvalidHEIC  string            `json:"invalid_heic"`
	}{copyFiles(m, root), renders, "image/jpeg@1", "image", hashes,
		"invalid_argument", "limit_exceeded", "unsupported", "invalid_argument"}
	fmt.Println(encode(output))
}
