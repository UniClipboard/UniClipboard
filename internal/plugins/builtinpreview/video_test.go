package builtinpreview_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"math"
	"strings"
	"testing"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/plugins/builtinclassify"
	"github.com/uniclipboard/unic/internal/plugins/builtinpreview"
	"github.com/uniclipboard/unic/plugin"
)

// ---- Synthetic valid container builders ----

func mp4Box(boxType string, payload []byte) []byte {
	out := make([]byte, 8+len(payload))
	binary.BigEndian.PutUint32(out[0:4], uint32(len(out)))
	copy(out[4:8], boxType)
	copy(out[8:], payload)
	return out
}

func mp4FullBox(boxType string, ver byte, payload []byte) []byte {
	full := make([]byte, 4+len(payload))
	full[0] = ver
	copy(full[4:], payload)
	return mp4Box(boxType, full)
}

func makeSyntheticMP4(brand string, durSec int, w, h, fps int, rotated90 bool, vCodec, aCodec string) []byte {
	ftyp := mp4Box("ftyp", append([]byte(brand), make([]byte, 12)...))

	// mvhd v0: creation(4), mod(4), timescale(4), duration(4), rest
	mvhdBody := make([]byte, 96)
	binary.BigEndian.PutUint32(mvhdBody[8:12], 1000)
	binary.BigEndian.PutUint32(mvhdBody[12:16], uint32(durSec*1000))
	mvhd := mp4FullBox("mvhd", 0, mvhdBody)

	// Video track
	tkhdBody := make([]byte, 80)
	// Identity matrix at offset 36 (after ver+flags, offset 40 inside fullbox payload)
	if rotated90 {
		// 90 deg rotation: a=0, b=1<<16, c=-1<<16, d=0
		binary.BigEndian.PutUint32(tkhdBody[36:40], 0)
		binary.BigEndian.PutUint32(tkhdBody[40:44], 1<<16)
		binary.BigEndian.PutUint32(tkhdBody[48:52], 0xFFFF0000)
		binary.BigEndian.PutUint32(tkhdBody[52:56], 0)
	} else {
		binary.BigEndian.PutUint32(tkhdBody[36:40], 1<<16)
		binary.BigEndian.PutUint32(tkhdBody[52:56], 1<<16)
	}
	binary.BigEndian.PutUint32(tkhdBody[72:76], uint32(w)<<16)
	binary.BigEndian.PutUint32(tkhdBody[76:80], uint32(h)<<16)
	tkhd := mp4FullBox("tkhd", 0, tkhdBody)

	mdhdBody := make([]byte, 20)
	binary.BigEndian.PutUint32(mdhdBody[8:12], uint32(fps*1000))
	binary.BigEndian.PutUint32(mdhdBody[12:16], uint32(durSec*fps*1000))
	mdhd := mp4FullBox("mdhd", 0, mdhdBody)

	hdlrBody := make([]byte, 20)
	copy(hdlrBody[4:8], "vide")
	hdlr := mp4FullBox("hdlr", 0, hdlrBody)

	stsdBody := make([]byte, 16)
	binary.BigEndian.PutUint32(stsdBody[0:4], 1) // entry count
	binary.BigEndian.PutUint32(stsdBody[4:8], 12)
	copy(stsdBody[8:12], vCodec)
	stsd := mp4FullBox("stsd", 0, stsdBody)

	sttsBody := make([]byte, 12)
	binary.BigEndian.PutUint32(sttsBody[0:4], 1)
	binary.BigEndian.PutUint32(sttsBody[4:8], uint32(durSec*fps))
	binary.BigEndian.PutUint32(sttsBody[8:12], 1000)
	stts := mp4FullBox("stts", 0, sttsBody)

	mdiaPayload := bytes.Join([][]byte{mdhd, hdlr, mp4Box("minf", mp4Box("stbl", append(stsd, stts...)))}, nil)
	vTrak := mp4Box("trak", append(tkhd, mp4Box("mdia", mdiaPayload)...))

	moovPayload := append(mvhd, vTrak...)
	if aCodec != "" {
		aHdlrBody := make([]byte, 20)
		copy(aHdlrBody[4:8], "soun")
		aHdlr := mp4FullBox("hdlr", 0, aHdlrBody)

		aStsdBody := make([]byte, 16)
		binary.BigEndian.PutUint32(aStsdBody[0:4], 1)
		binary.BigEndian.PutUint32(aStsdBody[4:8], 12)
		copy(aStsdBody[8:12], aCodec)
		aStsd := mp4FullBox("stsd", 0, aStsdBody)

		aTrak := mp4Box("trak", mp4Box("mdia", append(aHdlr, mp4Box("minf", mp4Box("stbl", aStsd))...)))
		moovPayload = append(moovPayload, aTrak...)
	}

	return append(ftyp, mp4Box("moov", moovPayload)...)
}

func ebmlElem(id []byte, payload []byte) []byte {
	var sz []byte
	n := len(payload)
	if n < 0x7F {
		sz = []byte{byte(0x80 | n)}
	} else {
		sz = []byte{byte(0x40 | (n >> 8)), byte(n & 0xFF)}
	}
	out := make([]byte, 0, len(id)+len(sz)+len(payload))
	out = append(out, id...)
	out = append(out, sz...)
	out = append(out, payload...)
	return out
}

func makeSyntheticWebM(durSec float64, w, h, fps int, vCodec, aCodec string) []byte {
	header := ebmlElem([]byte{0x1A, 0x45, 0xDF, 0xA3}, ebmlElem([]byte{0x42, 0x82}, []byte("webm")))

	tsScale := make([]byte, 4)
	binary.BigEndian.PutUint32(tsScale, 1_000_000)
	durBytes := make([]byte, 8)
	binary.BigEndian.PutUint64(durBytes, math.Float64bits(durSec*1000.0))
	info := ebmlElem([]byte{0x15, 0x49, 0xA9, 0x66}, append(
		ebmlElem([]byte{0x2A, 0xD7, 0xB1}, tsScale),
		ebmlElem([]byte{0x44, 0x89}, durBytes)...,
	))

	wBytes := make([]byte, 2)
	binary.BigEndian.PutUint16(wBytes, uint16(w))
	hBytes := make([]byte, 2)
	binary.BigEndian.PutUint16(hBytes, uint16(h))
	videoElem := ebmlElem([]byte{0xE0}, append(
		ebmlElem([]byte{0xB0}, wBytes),
		ebmlElem([]byte{0xBA}, hBytes)...,
	))
	defDur := make([]byte, 4)
	binary.BigEndian.PutUint32(defDur, uint32(1_000_000_000/fps))

	vEntry := ebmlElem([]byte{0xAE}, bytes.Join([][]byte{
		ebmlElem([]byte{0x83}, []byte{1}),
		ebmlElem([]byte{0x86}, []byte(vCodec)),
		ebmlElem([]byte{0x23, 0xE3, 0x83}, defDur),
		videoElem,
	}, nil))

	tracksPayload := vEntry
	if aCodec != "" {
		aEntry := ebmlElem([]byte{0xAE}, bytes.Join([][]byte{
			ebmlElem([]byte{0x83}, []byte{2}),
			ebmlElem([]byte{0x86}, []byte(aCodec)),
		}, nil))
		tracksPayload = append(tracksPayload, aEntry...)
	}
	tracks := ebmlElem([]byte{0x16, 0x54, 0xAE, 0x6B}, tracksPayload)
	segment := ebmlElem([]byte{0x18, 0x53, 0x80, 0x67}, append(info, tracks...))
	return append(header, segment...)
}

func riffChunk(fourCC string, payload []byte) []byte {
	out := make([]byte, 8+len(payload))
	copy(out[0:4], fourCC)
	binary.LittleEndian.PutUint32(out[4:8], uint32(len(payload)))
	copy(out[8:], payload)
	if len(payload)%2 == 1 {
		out = append(out, 0)
	}
	return out
}

func makeSyntheticAVI(frames, w, h, fps int, vCodec string, withAudio bool) []byte {
	avih := make([]byte, 56)
	binary.LittleEndian.PutUint32(avih[0:4], uint32(1_000_000/fps))
	binary.LittleEndian.PutUint32(avih[16:20], uint32(frames))
	binary.LittleEndian.PutUint32(avih[32:36], uint32(w))
	binary.LittleEndian.PutUint32(avih[36:40], uint32(h))

	vStrh := make([]byte, 16)
	copy(vStrh[0:4], "vids")
	copy(vStrh[4:8], vCodec)
	vStrl := riffChunk("LIST", append([]byte("strl"), riffChunk("strh", vStrh)...))

	hdrlBody := append([]byte("hdrl"), riffChunk("avih", avih)...)
	hdrlBody = append(hdrlBody, vStrl...)
	if withAudio {
		aStrh := make([]byte, 16)
		copy(aStrh[0:4], "auds")
		hdrlBody = append(hdrlBody, riffChunk("LIST", append([]byte("strl"), riffChunk("strh", aStrh)...))...)
	}
	return riffChunk("RIFF", append([]byte("AVI "), riffChunk("LIST", hdrlBody)...))
}

// ---- Unit Tests ----

func TestParseVideoHeadersMP4MOVWebMAVI(t *testing.T) {
	t.Run("4K landscape HEVC MP4 with AAC", func(t *testing.T) {
		raw := makeSyntheticMP4("isom", 102, 3840, 2160, 60, false, "hvc1", "mp4a")
		vp := builtinpreview.ParseVideoHeaderBytes(raw, 184*1024*1024, "MP4")
		if vp.Container != "MP4" || vp.Width != 3840 || vp.Height != 2160 || vp.FPS != 60 {
			t.Fatalf("unexpected mp4 dims/fps: %+v", vp)
		}
		if vp.DurationMS != 102000 || vp.FormatDuration() != "01:42" {
			t.Fatalf("unexpected duration: %+v", vp)
		}
		if vp.VideoCodec != "HEVC" || vp.AudioCodec != "AAC" || vp.HasAudio == nil || !*vp.HasAudio {
			t.Fatalf("unexpected codecs/audio: %+v", vp)
		}
		if vp.Portrait() || vp.ResolutionTier() != "4K" || vp.AspectLabel() != "16:9" {
			t.Fatalf("unexpected aspect/tier: %+v", vp)
		}
		if vp.BitrateBPS <= 0 || !strings.Contains(vp.FormatBitrate(), "Mbps") {
			t.Fatalf("unexpected bitrate: %+v (%q)", vp.BitrateBPS, vp.FormatBitrate())
		}
	})

	t.Run("rotated 90deg portrait MOV", func(t *testing.T) {
		raw := makeSyntheticMP4("qt  ", 28, 2532, 1170, 60, true, "hvc1", "mp4a")
		vp := builtinpreview.ParseVideoHeaderBytes(raw, 41*1024*1024, "MOV")
		if vp.Container != "MOV" || !vp.Portrait() || vp.Width != 1170 || vp.Height != 2532 {
			t.Fatalf("expected rotated portrait MOV, got %+v", vp)
		}
		if vp.AspectLabel() != "9:16" {
			t.Fatalf("aspect=%q", vp.AspectLabel())
		}
	})

	t.Run("silent WebM VP9", func(t *testing.T) {
		raw := makeSyntheticWebM(14, 1920, 1080, 30, "V_VP9", "")
		vp := builtinpreview.ParseVideoHeaderBytes(raw, 5*1024*1024, "WebM")
		if vp.Container != "WebM" || vp.Width != 1920 || vp.Height != 1080 || vp.FPS != 30 {
			t.Fatalf("unexpected webm metadata: %+v", vp)
		}
		if vp.VideoCodec != "VP9" || vp.HasAudio == nil || *vp.HasAudio {
			t.Fatalf("expected silent VP9 WebM, got %+v", vp)
		}
		if vp.FormatDuration() != "00:14" || vp.ResolutionTier() != "1080p" {
			t.Fatalf("unexpected duration/tier: %+v", vp)
		}
	})

	t.Run("AVI with H264 and audio", func(t *testing.T) {
		raw := makeSyntheticAVI(240, 1280, 720, 24, "H264", true)
		vp := builtinpreview.ParseVideoHeaderBytes(raw, 12*1024*1024, "AVI")
		if vp.Container != "AVI" || vp.Width != 1280 || vp.Height != 720 || vp.FPS != 24 || vp.VideoCodec != "H.264" {
			t.Fatalf("unexpected avi metadata: %+v", vp)
		}
		if vp.HasAudio == nil || !*vp.HasAudio || vp.FormatDuration() != "00:10" {
			t.Fatalf("unexpected avi audio/duration: %+v", vp)
		}
	})

	t.Run("moov-at-end graceful container fallback", func(t *testing.T) {
		ftyp := mp4Box("ftyp", append([]byte("isom"), make([]byte, 12)...))
		mdatHdr := make([]byte, 8)
		binary.BigEndian.PutUint32(mdatHdr[0:4], 100<<20) // 100 MB mdat beyond head buffer
		copy(mdatHdr[4:8], "mdat")
		raw := append(ftyp, mdatHdr...)
		vp := builtinpreview.ParseVideoHeaderBytes(raw, 100<<20, "MP4")
		if vp.Container != "MP4" || !vp.Valid() || vp.Width != 0 || vp.DurationMS != 0 {
			t.Fatalf("expected clean container fallback, got %+v", vp)
		}
	})
}

type fakeFileEnrichContext struct {
	item   plugin.Item
	parts  []plugin.ActionPart
	data   [][]byte
	opens  int
	result plugin.EnrichmentResult
	set    bool
}

func (f *fakeFileEnrichContext) Trigger() string            { return plugin.EnrichTriggerOnCommit }
func (f *fakeFileEnrichContext) Item() plugin.Item          { return f.item }
func (f *fakeFileEnrichContext) Parts() []plugin.ActionPart { return f.parts }
func (f *fakeFileEnrichContext) OpenPart(_ context.Context, idx int) (io.ReadCloser, error) {
	f.opens++
	return io.NopCloser(bytes.NewReader(f.data[idx])), nil
}
func (f *fakeFileEnrichContext) SetResult(res plugin.EnrichmentResult) error {
	f.result = res
	f.set = true
	return nil
}

func TestVideoPreviewProviderMultiFileSkipAndToggle(t *testing.T) {
	mp4 := makeSyntheticMP4("isom", 54, 2560, 1440, 60, false, "avc1", "mp4a")

	p, err := builtinpreview.New(builtinpreview.Settings{})
	if err != nil {
		t.Fatal(err)
	}

	// Multi-file clip containing 2 videos + 1 subtitle.
	fc := &fakeFileEnrichContext{
		item: plugin.Item{ID: "h1", Type: "files"},
		parts: []plugin.ActionPart{
			{File: true, Name: "teaser-zh.mp4", MIME: "video/mp4", Size: int64(len(mp4))},
			{File: true, Name: "teaser-en.mp4", MIME: "video/mp4", Size: int64(len(mp4))},
			{File: true, Name: "subtitles.srt", MIME: "text/plain", Size: 20},
		},
		data: [][]byte{mp4, mp4, []byte("1\n00:00:00 --> 00:00:02")},
	}
	if err := p.Enrich(context.Background(), fc); err != nil {
		t.Fatalf("Enrich: %v", err)
	}
	if !fc.set || fc.result.Status != plugin.EnrichStatusOK || len(fc.result.Annotations) != 1 {
		t.Fatalf("unexpected enrich result: %+v", fc.result)
	}
	if fc.opens != 1 {
		t.Fatalf("expected only first video header opened, got opens=%d", fc.opens)
	}
	var got builtinpreview.VideoPreview
	if err := json.Unmarshal(fc.result.Annotations[0].PayloadJSON, &got); err != nil {
		t.Fatal(err)
	}
	if got.FileCount != 3 || got.VideoCount != 2 || got.Filename != "teaser-zh.mp4" || got.VideoCodec != "H.264" {
		t.Fatalf("unexpected multi-file video preview: %+v", got)
	}

	// Non-video file is skipped with zero opens.
	nonVideo := &fakeFileEnrichContext{
		item:  plugin.Item{ID: "h2", Type: "files"},
		parts: []plugin.ActionPart{{File: true, Name: "notes.pdf", MIME: "application/pdf", Size: 128}},
		data:  [][]byte{[]byte("%PDF-1.7")},
	}
	if err := p.Enrich(context.Background(), nonVideo); err != nil {
		t.Fatal(err)
	}
	if nonVideo.result.Status != plugin.EnrichStatusSkipped || nonVideo.opens != 0 {
		t.Fatalf("expected skipped with 0 opens, got status=%q opens=%d", nonVideo.result.Status, nonVideo.opens)
	}

	// Disabling video_preview skips with zero opens.
	off := false
	pOff, err := builtinpreview.New(builtinpreview.Settings{VideoPreview: &off})
	if err != nil {
		t.Fatal(err)
	}
	fcOff := &fakeFileEnrichContext{
		item:  plugin.Item{ID: "h3", Type: "files"},
		parts: []plugin.ActionPart{{File: true, Name: "demo.mp4", MIME: "video/mp4", Size: int64(len(mp4))}},
		data:  [][]byte{mp4},
	}
	if err := pOff.Enrich(context.Background(), fcOff); err != nil {
		t.Fatal(err)
	}
	if fcOff.result.Status != plugin.EnrichStatusSkipped || fcOff.opens != 0 {
		t.Fatalf("expected disabled video_preview to skip with 0 opens, got status=%q opens=%d", fcOff.result.Status, fcOff.opens)
	}
}

func TestBuiltinSmartPreviewVideoEngineSearchIntegration(t *testing.T) {
	classify, err := builtinclassify.New(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	preview, err := builtinpreview.New(builtinpreview.Settings{})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	e, err := engine.New(ctx, engine.Options{
		DataDir: canonicalTempDir(t),
		Plugins: []engineapi.PluginInstance{
			{Plugin: classify},
			{Plugin: preview, Builtin: true},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = e.Close(context.Background()) }()
	if err := e.Start(ctx); err != nil {
		t.Fatal(err)
	}

	raw := makeSyntheticMP4("isom", 102, 3840, 2160, 60, false, "hvc1", "mp4a")
	h, err := e.ImportContent(ctx, engineapi.ContentInput{
		Files: []engineapi.FileInput{{
			Name:   "unic-demo.mp4",
			MIME:   "video/mp4",
			Size:   int64(len(raw)),
			Reader: bytes.NewReader(raw),
		}},
	})
	if err != nil {
		t.Fatalf("ImportContent: %v", err)
	}
	res, err := e.CommitContent(ctx, engineapi.CommitRequest{
		RequestID: "req-video-1",
		LeaseID:   h.LeaseID,
	})
	_ = e.ReleaseContent(ctx, h.LeaseID)
	if err != nil {
		t.Fatalf("CommitContent: %v", err)
	}

	anns := waitForAnnotations(t, e, res.HistoryID, 1)
	if anns[0].Type != builtinpreview.VideoAnnotation {
		t.Fatalf("ann type=%q want %q", anns[0].Type, builtinpreview.VideoAnnotation)
	}
	var got builtinpreview.VideoPreview
	if err := json.Unmarshal(anns[0].Payload, &got); err != nil {
		t.Fatal(err)
	}
	if got.Container != "MP4" || got.Width != 3840 || got.Height != 2160 || got.VideoCodec != "HEVC" {
		t.Fatalf("unexpected persisted video annotation: %+v", got)
	}

	// Verify derived search tokens ("4K", "HEVC") find the video clip.
	for _, query := range []string{"4K", "HEVC"} {
		sr, err := e.SearchHistory(ctx, engineapi.HistorySearchRequest{
			Query: engineapi.HistorySearchQuery{TextTerms: []string{query}},
		})
		if err != nil {
			t.Fatalf("SearchHistory(%q): %v", query, err)
		}
		if len(sr.Hits) != 1 || sr.Hits[0].Item.ID != res.HistoryID || sr.Hits[0].Preview.MatchKind != "video_meta" {
			t.Fatalf("SearchHistory(%q) = %+v, want %s (matchKind=video_meta)", query, sr.Hits, res.HistoryID)
		}
	}
}
