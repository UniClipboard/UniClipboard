//go:build !unic_client

package builtinpreview

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/uniclipboard/unic/plugin"
)

const (
	// VideoAnnotation is the versioned Smart Preview annotation for video files.
	VideoAnnotation = "video_preview.v1"

	// maxVideoHeaderBytes bounds how much of a video file header builtin.preview
	// reads sequentially. This keeps header inspection sub-millisecond and
	// prevents large files (e.g., 2 GB recordings) from causing heavy I/O.
	maxVideoHeaderBytes = 512 << 10
)

// VideoPreview holds lightweight, pure-Go container metadata for a video file
// (or a multi-file clip containing video files). It intentionally carries zero
// decoded frames; external enricher plugins may override video_preview.v1 with
// richer assets according to plugins.order.
type VideoPreview struct {
	Filename   string `json:"filename,omitempty"`
	Container  string `json:"container"`
	DurationMS int64  `json:"duration_ms,omitempty"`
	Width      int    `json:"width,omitempty"`
	Height     int    `json:"height,omitempty"`
	FPS        int    `json:"fps,omitempty"`
	VideoCodec string `json:"video_codec,omitempty"`
	AudioCodec string `json:"audio_codec,omitempty"`
	HasAudio   *bool  `json:"has_audio,omitempty"`
	BitrateBPS int64  `json:"bitrate_bps,omitempty"`
	FileCount  int    `json:"file_count,omitempty"`
	VideoCount int    `json:"video_count,omitempty"`
}

// Valid reports whether p is safe and well-formed for display.
func (p VideoPreview) Valid() bool {
	if p.Container == "" || len(p.Container) > 16 || !validPreviewToken(p.Container) {
		return false
	}
	if len(p.Filename) > 256 || (p.Filename != "" && !validPreviewToken(p.Filename)) {
		return false
	}
	if len(p.VideoCodec) > 32 || (p.VideoCodec != "" && !validPreviewToken(p.VideoCodec)) {
		return false
	}
	if len(p.AudioCodec) > 32 || (p.AudioCodec != "" && !validPreviewToken(p.AudioCodec)) {
		return false
	}
	if p.DurationMS < 0 || p.Width < 0 || p.Height < 0 || p.FPS < 0 || p.BitrateBPS < 0 || p.FileCount < 0 || p.VideoCount < 0 {
		return false
	}
	return true
}

// Portrait reports whether parsed dimensions indicate a vertical video.
func (p VideoPreview) Portrait() bool {
	return p.Width > 0 && p.Height > 0 && p.Height > p.Width
}

// Equal reports whether p and o carry identical video preview metadata.
func (p VideoPreview) Equal(o VideoPreview) bool {
	if p.Filename != o.Filename || p.Container != o.Container || p.DurationMS != o.DurationMS ||
		p.Width != o.Width || p.Height != o.Height || p.FPS != o.FPS ||
		p.VideoCodec != o.VideoCodec || p.AudioCodec != o.AudioCodec ||
		p.BitrateBPS != o.BitrateBPS || p.FileCount != o.FileCount || p.VideoCount != o.VideoCount {
		return false
	}
	if (p.HasAudio == nil) != (o.HasAudio == nil) {
		return false
	}
	return p.HasAudio == nil || *p.HasAudio == *o.HasAudio
}

// ResolutionTier returns a compact resolution label such as "4K", "2K",
// "1080p", "720p", or "" when dimensions are unknown.
func (p VideoPreview) ResolutionTier() string {
	if p.Width <= 0 || p.Height <= 0 {
		return ""
	}
	shortSide := min(p.Width, p.Height)
	longSide := max(p.Width, p.Height)
	switch {
	case shortSide >= 2160 || longSide >= 3840:
		return "4K"
	case shortSide >= 1440 || longSide >= 2560:
		return "2K"
	case shortSide >= 1080 || longSide >= 1920:
		return "1080p"
	case shortSide >= 720 || longSide >= 1280:
		return "720p"
	case shortSide >= 480:
		return "480p"
	default:
		return fmt.Sprintf("%dp", shortSide)
	}
}

// AspectLabel returns a short aspect badge ("16:9", "9:16", "4:3", "1:1", etc.)
// or the container name when dimensions are unavailable.
func (p VideoPreview) AspectLabel() string {
	if p.Width <= 0 || p.Height <= 0 {
		return p.Container
	}
	ratio := float64(p.Width) / float64(p.Height)
	switch {
	case math.Abs(ratio-16.0/9.0) < 0.08:
		return "16:9"
	case math.Abs(ratio-9.0/16.0) < 0.06:
		return "9:16"
	case math.Abs(ratio-1.0) < 0.05:
		return "1:1"
	case math.Abs(ratio-4.0/3.0) < 0.06:
		return "4:3"
	case math.Abs(ratio-3.0/4.0) < 0.06:
		return "3:4"
	case math.Abs(ratio-21.0/9.0) < 0.12:
		return "21:9"
	case p.Portrait():
		return "9:16"
	default:
		return "16:9"
	}
}

// FormatDuration formats DurationMS as MM:SS or H:MM:SS ("" if unknown).
func (p VideoPreview) FormatDuration() string {
	if p.DurationMS <= 0 {
		return ""
	}
	totalSec := int64(math.Round(float64(p.DurationMS) / 1000.0))
	if totalSec <= 0 {
		totalSec = 1
	}
	h := totalSec / 3600
	m := (totalSec % 3600) / 60
	s := totalSec % 60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%02d:%02d", m, s)
}

// FormatBitrate formats BitrateBPS as e.g. "18.4 Mbps" or "820 Kbps" ("" if unknown).
func (p VideoPreview) FormatBitrate() string {
	if p.BitrateBPS <= 0 {
		return ""
	}
	if p.BitrateBPS >= 1_000_000 {
		return fmt.Sprintf("%.1f Mbps", float64(p.BitrateBPS)/1_000_000.0)
	}
	if p.BitrateBPS >= 1_000 {
		return fmt.Sprintf("%.0f Kbps", float64(p.BitrateBPS)/1_000.0)
	}
	return fmt.Sprintf("%d bps", p.BitrateBPS)
}

func validPreviewToken(s string) bool {
	return utf8.ValidString(s) && !strings.ContainsFunc(s, func(r rune) bool {
		return unicode.IsControl(r)
	})
}

// IsVideoFilename reports whether name has a recognized video file extension.
func IsVideoFilename(name string) bool {
	return VideoContainerFromName(name) != ""
}

// VideoContainerFromName maps a filename extension to a canonical container name.
func VideoContainerFromName(name string) string {
	switch strings.ToLower(filepath.Ext(strings.TrimSpace(name))) {
	case ".mp4":
		return "MP4"
	case ".m4v":
		return "M4V"
	case ".mov":
		return "MOV"
	case ".webm":
		return "WebM"
	case ".mkv":
		return "MKV"
	case ".avi":
		return "AVI"
	default:
		return ""
	}
}

func videoContainerFromMIME(mime string) string {
	m := strings.ToLower(strings.TrimSpace(strings.Split(mime, ";")[0]))
	switch m {
	case "video/mp4":
		return "MP4"
	case "video/quicktime":
		return "MOV"
	case "video/webm":
		return "WebM"
	case "video/x-matroska", "video/matroska":
		return "MKV"
	case "video/x-msvideo", "video/avi":
		return "AVI"
	case "video/x-m4v":
		return "M4V"
	default:
		return ""
	}
}

type videoPreviewProvider struct{}

func (videoPreviewProvider) AnnotationType() string { return VideoAnnotation }
func (videoPreviewProvider) RequiredTags() []string { return nil }
func (videoPreviewProvider) Enabled(s resolvedSettings) bool {
	return s.videoPreview
}

func (videoPreviewProvider) Enrich(ctx context.Context, item plugin.Item, source plugin.ActionSource, _ resolvedSettings, _ bool) (providerOutput, bool, error) {
	if item.Type != "files" {
		return providerOutput{}, false, nil
	}
	parts := source.Parts()
	if len(parts) == 0 {
		return providerOutput{}, false, nil
	}

	firstVideoIdx := -1
	videoCount := 0
	fileCount := 0
	for i, part := range parts {
		if !part.File {
			continue
		}
		fileCount++
		if VideoContainerFromName(part.Name) != "" || videoContainerFromMIME(part.MIME) != "" {
			if firstVideoIdx < 0 {
				firstVideoIdx = i
			}
			videoCount++
		}
	}
	if firstVideoIdx < 0 {
		return providerOutput{}, false, nil
	}

	part := parts[firstVideoIdx]
	container := VideoContainerFromName(part.Name)
	if container == "" {
		container = videoContainerFromMIME(part.MIME)
	}
	baseName := filepath.Base(strings.TrimSpace(part.Name))
	if baseName == "." || baseName == string(filepath.Separator) {
		baseName = ""
	}
	if len(baseName) > 256 {
		baseName = baseName[:256]
	}

	vp := VideoPreview{
		Filename:   baseName,
		Container:  container,
		FileCount:  fileCount,
		VideoCount: videoCount,
	}

	if part.Size > 0 {
		r, err := source.OpenPart(ctx, firstVideoIdx)
		if err == nil {
			head, rerr := io.ReadAll(io.LimitReader(r, maxVideoHeaderBytes))
			_ = r.Close()
			if rerr == nil && len(head) >= 12 {
				parseVideoHeader(head, part.Size, &vp)
			}
		}
	}

	if vp.BitrateBPS == 0 && vp.DurationMS > 0 && part.Size > 0 {
		vp.BitrateBPS = int64(float64(part.Size*8) / (float64(vp.DurationMS) / 1000.0))
	}

	if !vp.Valid() {
		return providerOutput{}, false, nil
	}
	out, ok, err := previewAnnotation(VideoAnnotation, vp)
	if err != nil || !ok {
		return out, ok, err
	}
	if docText := buildVideoSearchText(vp); docText != "" {
		out.searchDocs = []plugin.EnrichmentSearchDoc{{
			Kind: "video_meta",
			Text: docText,
		}}
	}
	return out, true, nil
}

func buildVideoSearchText(vp VideoPreview) string {
	var tokens []string
	add := func(s string) {
		if s = strings.TrimSpace(s); s != "" {
			tokens = append(tokens, s)
		}
	}
	add(vp.Container)
	if tier := vp.ResolutionTier(); tier != "" {
		add(tier)
	}
	if vp.Width > 0 && vp.Height > 0 {
		add(fmt.Sprintf("%dx%d", vp.Width, vp.Height))
		if vp.Portrait() {
			add("竖屏")
			add("portrait")
		} else {
			add("横屏")
			add("landscape")
		}
	}
	if vp.FPS > 0 {
		add(fmt.Sprintf("%dfps", vp.FPS))
	}
	add(vp.VideoCodec)
	add(vp.AudioCodec)
	if vp.HasAudio != nil && !*vp.HasAudio {
		add("无音轨")
		add("静音")
		add("muted")
	}
	return strings.Join(tokens, " ")
}

// ParseVideoHeaderBytes parses container-level video metadata from the leading
// bytes of an MP4/MOV/M4V, WebM/MKV, or AVI file. Exported for testing.
func ParseVideoHeaderBytes(head []byte, totalBytes int64, fallbackContainer string) VideoPreview {
	vp := VideoPreview{Container: fallbackContainer}
	parseVideoHeader(head, totalBytes, &vp)
	if vp.BitrateBPS == 0 && vp.DurationMS > 0 && totalBytes > 0 {
		vp.BitrateBPS = int64(float64(totalBytes*8) / (float64(vp.DurationMS) / 1000.0))
	}
	return vp
}

func parseVideoHeader(head []byte, totalBytes int64, vp *VideoPreview) {
	switch {
	case len(head) >= 8 && string(head[4:8]) == "ftyp":
		parseISOBMFF(head, vp)
	case len(head) >= 4 && head[0] == 0x1A && head[1] == 0x45 && head[2] == 0xDF && head[3] == 0xA3:
		parseEBML(head, vp)
	case len(head) >= 12 && string(head[0:4]) == "RIFF" && string(head[8:12]) == "AVI ":
		parseAVI(head, vp)
	default:
		// Some QuickTime files begin directly with moov/wide/free before ftyp.
		if len(head) >= 8 && (string(head[4:8]) == "moov" || string(head[4:8]) == "wide" || string(head[4:8]) == "free") {
			parseISOBMFF(head, vp)
		}
	}
	if vp.BitrateBPS == 0 && vp.DurationMS > 0 && totalBytes > 0 {
		vp.BitrateBPS = int64(float64(totalBytes*8) / (float64(vp.DurationMS) / 1000.0))
	}
}

// ---- ISOBMFF (MP4 / MOV / M4V) parser ----

func parseISOBMFF(buf []byte, vp *VideoPreview) {
	var hasVideo, hasAudio bool
	walkBoxes(buf, func(boxType string, payload []byte) {
		switch boxType {
		case "ftyp":
			if len(payload) >= 4 {
				brand := string(payload[0:4])
				switch brand {
				case "qt  ":
					vp.Container = "MOV"
				case "M4V ", "M4VH", "M4VP":
					vp.Container = "M4V"
				default:
					if vp.Container == "" {
						vp.Container = "MP4"
					}
				}
			}
		case "moov":
			parseMoov(payload, vp, &hasVideo, &hasAudio)
		}
	})
	if hasVideo {
		a := hasAudio
		vp.HasAudio = &a
	}
}

func walkBoxes(buf []byte, fn func(boxType string, payload []byte)) {
	for off := 0; off+8 <= len(buf); {
		size := uint64(binary.BigEndian.Uint32(buf[off : off+4]))
		boxType := string(buf[off+4 : off+8])
		hdr := 8
		switch size {
		case 1:
			if off+16 > len(buf) {
				return
			}
			size = binary.BigEndian.Uint64(buf[off+8 : off+16])
			hdr = 16
		case 0:
			size = uint64(len(buf) - off)
		}
		if size < uint64(hdr) {
			return
		}
		end := uint64(off) + size
		if end > uint64(len(buf)) {
			// If a container box like moov is partially present in the head buffer,
			// still inspect what we have; for opaque data like mdat, stop walking.
			if boxType == "moov" || boxType == "trak" || boxType == "mdia" || boxType == "minf" || boxType == "stbl" {
				fn(boxType, buf[off+hdr:])
			}
			return
		}
		fn(boxType, buf[off+hdr:int(end)])
		off = int(end)
	}
}

func parseMoov(moov []byte, vp *VideoPreview, hasVideo, hasAudio *bool) {
	walkBoxes(moov, func(boxType string, payload []byte) {
		switch boxType {
		case "mvhd":
			parseMvhd(payload, vp)
		case "trak":
			parseTrak(payload, vp, hasVideo, hasAudio)
		}
	})
}

func parseMvhd(p []byte, vp *VideoPreview) {
	if len(p) < 20 {
		return
	}
	ver := p[0]
	var timescale uint32
	var duration uint64
	if ver == 0 && len(p) >= 20 {
		timescale = binary.BigEndian.Uint32(p[12:16])
		duration = uint64(binary.BigEndian.Uint32(p[16:20]))
	} else if ver == 1 && len(p) >= 32 {
		timescale = binary.BigEndian.Uint32(p[20:24])
		duration = binary.BigEndian.Uint64(p[24:32])
	}
	if timescale > 0 && duration > 0 {
		vp.DurationMS = int64(float64(duration) * 1000.0 / float64(timescale))
	}
}

func parseTrak(trak []byte, vp *VideoPreview, hasVideo, hasAudio *bool) {
	var (
		tkW, tkH      int
		rotated90     bool
		hdlrType      string
		mdTimescale   uint32
		mdDuration    uint64
		codecFourCC   string
		sttsSamples   uint64
		sttsTotalTime uint64
	)
	walkBoxes(trak, func(boxType string, payload []byte) {
		switch boxType {
		case "tkhd":
			tkW, tkH, rotated90 = parseTkhd(payload)
		case "mdia":
			walkBoxes(payload, func(mt string, mp []byte) {
				switch mt {
				case "mdhd":
					mdTimescale, mdDuration = parseMdhd(mp)
				case "hdlr":
					if len(mp) >= 12 {
						hdlrType = string(mp[8:12])
					}
				case "minf":
					walkBoxes(mp, func(nt string, np []byte) {
						if nt != "stbl" {
							return
						}
						walkBoxes(np, func(st string, sp []byte) {
							switch st {
							case "stsd":
								if len(sp) >= 16 {
									codecFourCC = string(sp[12:16])
								}
							case "stts":
								sttsSamples, sttsTotalTime = parseStts(sp)
							}
						})
					})
				}
			})
		}
	})

	switch hdlrType {
	case "vide":
		*hasVideo = true
		if tkW > 0 && tkH > 0 && vp.Width == 0 {
			if rotated90 {
				tkW, tkH = tkH, tkW
			}
			vp.Width, vp.Height = tkW, tkH
		}
		if vp.VideoCodec == "" && codecFourCC != "" {
			vp.VideoCodec = mapMP4VideoCodec(codecFourCC)
		}
		if vp.FPS == 0 && mdTimescale > 0 {
			if sttsSamples > 0 && sttsTotalTime > 0 {
				fps := float64(sttsSamples) * float64(mdTimescale) / float64(sttsTotalTime)
				if fps >= 1 && fps <= 240 {
					vp.FPS = int(math.Round(fps))
				}
			} else if sttsSamples > 0 && mdDuration > 0 {
				fps := float64(sttsSamples) * float64(mdTimescale) / float64(mdDuration)
				if fps >= 1 && fps <= 240 {
					vp.FPS = int(math.Round(fps))
				}
			}
		}
	case "soun":
		*hasAudio = true
		if vp.AudioCodec == "" && codecFourCC != "" {
			vp.AudioCodec = mapMP4AudioCodec(codecFourCC)
		}
	}
}

func parseTkhd(p []byte) (w, h int, rotated90 bool) {
	if len(p) < 84 {
		return 0, 0, false
	}
	ver := p[0]
	matrixOff := 40
	dimOff := 76
	if ver == 1 {
		if len(p) < 96 {
			return 0, 0, false
		}
		matrixOff = 52
		dimOff = 88
	}
	a := int32(binary.BigEndian.Uint32(p[matrixOff : matrixOff+4]))
	b := int32(binary.BigEndian.Uint32(p[matrixOff+4 : matrixOff+8]))
	c := int32(binary.BigEndian.Uint32(p[matrixOff+12 : matrixOff+16]))
	d := int32(binary.BigEndian.Uint32(p[matrixOff+16 : matrixOff+20]))
	// 90° or 270° rotation has a==0, d==0, b!=0, c!=0 in the 16.16 matrix.
	if a == 0 && d == 0 && b != 0 && c != 0 {
		rotated90 = true
	}
	w = int(binary.BigEndian.Uint32(p[dimOff:dimOff+4]) >> 16)
	h = int(binary.BigEndian.Uint32(p[dimOff+4:dimOff+8]) >> 16)
	if w > 16384 || h > 16384 {
		return 0, 0, false
	}
	return w, h, rotated90
}

func parseMdhd(p []byte) (timescale uint32, duration uint64) {
	if len(p) < 20 {
		return 0, 0
	}
	if p[0] == 0 && len(p) >= 20 {
		return binary.BigEndian.Uint32(p[12:16]), uint64(binary.BigEndian.Uint32(p[16:20]))
	}
	if p[0] == 1 && len(p) >= 32 {
		return binary.BigEndian.Uint32(p[20:24]), binary.BigEndian.Uint64(p[24:32])
	}
	return 0, 0
}

func parseStts(p []byte) (samples, totalDelta uint64) {
	if len(p) < 8 {
		return 0, 0
	}
	count := int(binary.BigEndian.Uint32(p[4:8]))
	maxEntries := min(count, (len(p)-8)/8, 4096)
	for i := 0; i < maxEntries; i++ {
		off := 8 + i*8
		sc := uint64(binary.BigEndian.Uint32(p[off : off+4]))
		sd := uint64(binary.BigEndian.Uint32(p[off+4 : off+8]))
		samples += sc
		totalDelta += sc * sd
	}
	return samples, totalDelta
}

func mapMP4VideoCodec(fourCC string) string {
	switch fourCC {
	case "avc1", "avc3":
		return "H.264"
	case "hvc1", "hev1":
		return "HEVC"
	case "av01":
		return "AV1"
	case "vp09":
		return "VP9"
	case "vp08":
		return "VP8"
	case "mp4v":
		return "MPEG-4"
	case "apch", "apcn", "apcs", "apco", "ap4h", "ap4x":
		return "ProRes"
	default:
		return ""
	}
}

func mapMP4AudioCodec(fourCC string) string {
	switch fourCC {
	case "mp4a":
		return "AAC"
	case "Opus":
		return "Opus"
	case "fLaC":
		return "FLAC"
	case "alac":
		return "ALAC"
	case "ac-3", "ec-3":
		return "AC-3"
	case "lpcm", "sowt", "twos", "in24", "in32", "fl32":
		return "PCM"
	case ".mp3":
		return "MP3"
	default:
		return ""
	}
}

// ---- EBML (WebM / MKV) parser ----

func parseEBML(buf []byte, vp *VideoPreview) {
	var (
		tsScale  uint64 = 1_000_000 // default 1 ms in nanoseconds
		durUnits float64
		hasVideo bool
		hasAudio bool
	)
	walkEBML(buf, func(id uint32, data []byte) {
		switch id {
		case 0x1A45DFA3: // EBML Header
			walkEBML(data, func(cid uint32, cdata []byte) {
				if cid == 0x4282 { // DocType
					switch strings.ToLower(strings.TrimRight(string(cdata), "\x00")) {
					case "webm":
						vp.Container = "WebM"
					case "matroska":
						vp.Container = "MKV"
					}
				}
			})
		case 0x18538067: // Segment
			walkEBML(data, func(sid uint32, sdata []byte) {
				switch sid {
				case 0x1549A966: // Info
					walkEBML(sdata, func(iid uint32, idata []byte) {
						switch iid {
						case 0x2AD7B1: // TimestampScale
							if v := readEBMLUint(idata); v > 0 {
								tsScale = v
							}
						case 0x4489: // Duration (float32 or float64)
							durUnits = readEBMLFloat(idata)
						}
					})
				case 0x1654AE6B: // Tracks
					walkEBML(sdata, func(tid uint32, tdata []byte) {
						if tid != 0xAE { // TrackEntry
							return
						}
						parseEBMLTrack(tdata, vp, &hasVideo, &hasAudio)
					})
				}
			})
		}
	})
	if durUnits > 0 && tsScale > 0 {
		vp.DurationMS = int64(durUnits * float64(tsScale) / 1e6)
	}
	if hasVideo {
		a := hasAudio
		vp.HasAudio = &a
	}
}

func parseEBMLTrack(tdata []byte, vp *VideoPreview, hasVideo, hasAudio *bool) {
	var (
		trackType uint64
		codecID   string
		defDurNS  uint64
		w, h      int
	)
	walkEBML(tdata, func(id uint32, data []byte) {
		switch id {
		case 0x83: // TrackType (1=video, 2=audio)
			trackType = readEBMLUint(data)
		case 0x86: // CodecID
			codecID = strings.TrimRight(string(data), "\x00")
		case 0x23E383: // DefaultDuration (ns per frame)
			defDurNS = readEBMLUint(data)
		case 0xE0: // Video
			walkEBML(data, func(vid uint32, vdata []byte) {
				switch vid {
				case 0xB0: // PixelWidth
					w = int(readEBMLUint(vdata))
				case 0xBA: // PixelHeight
					h = int(readEBMLUint(vdata))
				}
			})
		}
	})
	switch trackType {
	case 1:
		*hasVideo = true
		if w > 0 && h > 0 && w <= 16384 && h <= 16384 && vp.Width == 0 {
			vp.Width, vp.Height = w, h
		}
		if vp.VideoCodec == "" {
			vp.VideoCodec = mapMatroskaVideoCodec(codecID)
		}
		if vp.FPS == 0 && defDurNS > 0 {
			fps := 1e9 / float64(defDurNS)
			if fps >= 1 && fps <= 240 {
				vp.FPS = int(math.Round(fps))
			}
		}
	case 2:
		*hasAudio = true
		if vp.AudioCodec == "" {
			vp.AudioCodec = mapMatroskaAudioCodec(codecID)
		}
	}
}

func walkEBML(buf []byte, fn func(id uint32, data []byte)) {
	for off := 0; off < len(buf); {
		id, idLen := readEBMLID(buf[off:])
		if idLen == 0 || off+idLen >= len(buf) {
			return
		}
		off += idLen
		size, szLen, unknown := readEBMLSize(buf[off:])
		if szLen == 0 {
			return
		}
		off += szLen
		if unknown || size > uint64(len(buf)-off) {
			// Segment / container elements often exceed the head buffer; descend into available bytes.
			if id == 0x18538067 || id == 0x1549A966 || id == 0x1654AE6B || id == 0xAE || id == 0xE0 {
				fn(id, buf[off:])
			}
			return
		}
		fn(id, buf[off:off+int(size)])
		off += int(size)
	}
}

func readEBMLID(b []byte) (uint32, int) {
	if len(b) == 0 || b[0] == 0 {
		return 0, 0
	}
	first := b[0]
	var n int
	switch {
	case first&0x80 != 0:
		n = 1
	case first&0x40 != 0:
		n = 2
	case first&0x20 != 0:
		n = 3
	case first&0x10 != 0:
		n = 4
	default:
		return 0, 0
	}
	if len(b) < n {
		return 0, 0
	}
	var id uint32
	for i := 0; i < n; i++ {
		id = (id << 8) | uint32(b[i])
	}
	return id, n
}

func readEBMLSize(b []byte) (size uint64, n int, unknown bool) {
	if len(b) == 0 || b[0] == 0 {
		return 0, 0, false
	}
	first := b[0]
	mask := byte(0x80)
	for n = 1; n <= 8; n++ {
		if first&mask != 0 {
			break
		}
		mask >>= 1
	}
	if n > 8 || len(b) < n {
		return 0, 0, false
	}
	v := uint64(first & (mask - 1))
	allOnes := uint64(mask - 1)
	for i := 1; i < n; i++ {
		v = (v << 8) | uint64(b[i])
		allOnes = (allOnes << 8) | 0xFF
	}
	return v, n, v == allOnes
}

func readEBMLUint(b []byte) uint64 {
	var v uint64
	for _, c := range b {
		v = (v << 8) | uint64(c)
	}
	return v
}

func readEBMLFloat(b []byte) float64 {
	switch len(b) {
	case 4:
		return float64(math.Float32frombits(binary.BigEndian.Uint32(b)))
	case 8:
		return math.Float64frombits(binary.BigEndian.Uint64(b))
	default:
		return 0
	}
}

func mapMatroskaVideoCodec(id string) string {
	switch {
	case strings.HasPrefix(id, "V_VP9"):
		return "VP9"
	case strings.HasPrefix(id, "V_VP8"):
		return "VP8"
	case strings.HasPrefix(id, "V_AV1"):
		return "AV1"
	case strings.Contains(id, "AVC"):
		return "H.264"
	case strings.Contains(id, "HEVC"):
		return "HEVC"
	case strings.HasPrefix(id, "V_MPEG4"):
		return "MPEG-4"
	default:
		return ""
	}
}

func mapMatroskaAudioCodec(id string) string {
	switch {
	case strings.HasPrefix(id, "A_OPUS"):
		return "Opus"
	case strings.HasPrefix(id, "A_VORBIS"):
		return "Vorbis"
	case strings.HasPrefix(id, "A_AAC"):
		return "AAC"
	case strings.HasPrefix(id, "A_FLAC"):
		return "FLAC"
	case strings.HasPrefix(id, "A_MPEG/L3"):
		return "MP3"
	case strings.HasPrefix(id, "A_AC3"), strings.HasPrefix(id, "A_EAC3"):
		return "AC-3"
	case strings.HasPrefix(id, "A_PCM"):
		return "PCM"
	default:
		return ""
	}
}

// ---- AVI (RIFF) parser ----

func parseAVI(buf []byte, vp *VideoPreview) {
	vp.Container = "AVI"
	var hasVideo, hasAudio bool
	if len(buf) < 12 {
		return
	}
	walkRIFF(buf[12:], func(fourCC string, payload []byte) {
		if fourCC == "LIST" && len(payload) >= 4 && string(payload[0:4]) == "hdrl" {
			walkRIFF(payload[4:], func(sub string, sp []byte) {
				switch sub {
				case "avih":
					if len(sp) >= 40 {
						usecPerFrame := binary.LittleEndian.Uint32(sp[0:4])
						totalFrames := binary.LittleEndian.Uint32(sp[16:20])
						w := int(binary.LittleEndian.Uint32(sp[32:36]))
						h := int(binary.LittleEndian.Uint32(sp[36:40]))
						if w > 0 && h > 0 && w <= 16384 && h <= 16384 {
							vp.Width, vp.Height = w, h
						}
						if usecPerFrame > 0 {
							fps := 1e6 / float64(usecPerFrame)
							if fps >= 1 && fps <= 240 {
								vp.FPS = int(math.Round(fps))
							}
							if totalFrames > 0 {
								vp.DurationMS = int64(uint64(usecPerFrame) * uint64(totalFrames) / 1000)
							}
						}
					}
				case "LIST":
					if len(sp) >= 4 && string(sp[0:4]) == "strl" {
						walkRIFF(sp[4:], func(st string, stp []byte) {
							if st == "strh" && len(stp) >= 8 {
								switch string(stp[0:4]) {
								case "vids":
									hasVideo = true
									if vp.VideoCodec == "" {
										vp.VideoCodec = mapAVIVideoCodec(string(stp[4:8]))
									}
								case "auds":
									hasAudio = true
								}
							}
						})
					}
				}
			})
		}
	})
	if hasVideo {
		a := hasAudio
		vp.HasAudio = &a
	}
}

func walkRIFF(buf []byte, fn func(fourCC string, payload []byte)) {
	for off := 0; off+8 <= len(buf); {
		fourCC := string(buf[off : off+4])
		sz := int(binary.LittleEndian.Uint32(buf[off+4 : off+8]))
		if sz < 0 || off+8+sz > len(buf) {
			return
		}
		fn(fourCC, buf[off+8:off+8+sz])
		off += 8 + sz
		if sz%2 == 1 && off < len(buf) {
			off++
		}
	}
}

func mapAVIVideoCodec(fourCC string) string {
	switch strings.ToUpper(strings.TrimRight(fourCC, "\x00")) {
	case "H264", "X264", "AVC1":
		return "H.264"
	case "HEVC", "H265", "X265":
		return "HEVC"
	case "XVID", "DIVX", "DX50", "FMP4":
		return "MPEG-4"
	case "MJPG":
		return "MJPEG"
	default:
		return ""
	}
}
