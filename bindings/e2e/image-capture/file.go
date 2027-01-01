package main

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"image"
	"image/png"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"time"

	"github.com/uniclipboard/unic/bindings/mobile"
	"github.com/uniclipboard/unic/engine"
	"github.com/uniclipboard/unic/engine/api"
)

func check(err error) {
	if err != nil {
		panic(err)
	}
}

func copyFiles(m *mobile.Engine, root string) map[string]string {
	results := map[string]string{}
	seq := 1
	for _, mime := range []string{"image/jpeg", "image/png", "image/tiff", "image/gif", "image/webp", "image/heic", "image/heif", "invalid"} {
		original := []byte("not an image")
		if mime != "invalid" {
			original = imageBytes(mime)
		}
		measure := mime == "image/png" && os.Getenv("UNIC_MOBILE_MEMORY") == "1"
		if measure {
			pixels := image.NewNRGBA(image.Rect(0, 0, 2048, 2048))
			_, _ = rand.NewChaCha8([32]byte{1}).Read(pixels.Pix)
			var encoded bytes.Buffer
			check(png.Encode(&encoded, pixels))
			original = encoded.Bytes()
		}
		file := decode[api.ContentHandle](must(m.ImportFileSource("photo.bin", "application/octet-stream", true, source{original, int64(len(original))})))
		saved := decode[engine.SubmissionResult](must(m.CommitContent(nil, encode(map[string]any{"request_id": "file-" + mime, "lease_id": file.LeaseID, "local_only": true}))))
		check(m.ReleaseContent(string(file.LeaseID)))
		id := string(saved.HistoryID)
		raw := must(m.BeginCopyFileImage(id, "fixture", strconv.Itoa(seq)))
		ticket := decode[map[string]any](raw)
		require(ticket["derive_png"] == true, "file must use local PNG copy")
		dest := filepath.Join(root, "file-"+filepath.Base(mime)+".png")
		var before, after runtime.MemStats
		if measure {
			runtime.GC()
			runtime.ReadMemStats(&before)
		}
		start := time.Now()
		prepared, err := m.PrepareFileImage(raw, dest)
		if measure {
			elapsed := time.Since(start)
			runtime.ReadMemStats(&after)
			results["png_bytes"] = strconv.Itoa(len(original))
			results["prepare_allocated_bytes"] = strconv.FormatUint(after.TotalAlloc-before.TotalAlloc, 10)
			results["prepare_us"] = strconv.FormatInt(elapsed.Microseconds(), 10)
			results["source_sha256"] = fmt.Sprintf("%x", sha256.Sum256(original))
		}
		lease := ticket["lease_id"].(string)
		if mime == "invalid" {
			require(errorCode(err) == "unsupported", "non-image must fail")
			_, stat := os.Stat(dest)
			require(os.IsNotExist(stat), "published invalid PNG")
			check(m.ReportApplyResult(encode(map[string]any{"token": ticket["token"], "outcome": "failed", "error_code": "unsupported"})))
			check(m.ReleaseContent(lease))
			results[mime] = "unsupported"
			continue
		}
		check(err)
		data := must(os.ReadFile(dest))
		_ = must(png.Decode(bytes.NewReader(data)))
		if mime == "image/png" {
			require(bytes.Equal(original, data), "PNG re-encoded")
		}
		marker := fmt.Sprintf("unic-image-write:%036d:%d", seq, seq)
		staged := decode[map[string]string](prepared)
		require(staged["fingerprint"] == fmt.Sprintf("img:%x", sha256.Sum256(data)), "PNG fingerprint mismatch")
		pngLease := staged["lease_id"]
		check(os.Remove(dest))
		_ = must(m.ExportPartToFile(pngLease, "p1", dest))
		require(bytes.Equal(data, must(os.ReadFile(dest))), "read-back lease lost PNG")
		seq++
		check(m.ReportApplyResult(encode(map[string]any{"token": ticket["token"], "outcome": "applied", "baseline_lease_id": pngLease, "epoch": "fixture", "sequence": seq, "copy_id": marker})))
		check(m.ReleaseContent(lease))
		check(m.ReleaseContent(pngLease))
		// A later clipboard callback imports fresh bytes after both apply leases are gone.
		observed := decode[api.ContentHandle](must(m.ImportRepresentationSource("image/png", marker, 0, source{data, int64(len(data))})))
		seq++
		result := decode[map[string]string](must(m.ObserveClipboard(encode(map[string]any{"mode": "change", "epoch": "fixture", "sequence": seq, "lease_id": observed.LeaseID, "copy_id": marker}))))
		require((result["disposition"] == "unchanged" || result["disposition"] == "echo") && result["operation_id"] == "" && result["history_id"] == "", "clipboard echo submitted")
		if mime == "image/jpeg" {
			seq++
			fresh := decode[map[string]string](must(m.ObserveClipboard(encode(map[string]any{
				"mode": "change", "epoch": "fixture", "sequence": seq,
				"lease_id": observed.LeaseID, "copy_id": "android-image:external",
			}))))
			require(fresh["history_id"] != "" && fresh["history_id"] != id, "external copy suppressed")
			results["external"] = fresh["disposition"]
		}
		check(m.ReleaseContent(string(observed.LeaseID)))
		item := decode[api.HistoryItem](must(m.GetHistoryItem(id)))
		require(item.Kind == api.HistoryFiles, "file history replaced")
		retained := decode[api.ContentHandle](must(m.RetainHistoryContent(id)))
		_ = must(m.ExportPartToFile(string(retained.LeaseID), string(retained.Content.Parts[0].ID), dest+".original"))
		check(m.ReleaseContent(string(retained.LeaseID)))
		require(bytes.Equal(original, must(os.ReadFile(dest+".original"))), "file bytes changed")
		results[mime] = result["disposition"]
	}
	return results
}
