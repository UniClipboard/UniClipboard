package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

type rawFrame struct {
	At  float64
	Img *image.RGBA
}

func detectH264Encoder(ctx context.Context) (string, error) {
	out, err := exec.CommandContext(ctx, "ffmpeg", "-hide_banner", "-encoders").Output()
	if err != nil {
		return "", fmt.Errorf("ffmpeg probe failed: %w", err)
	}
	s := string(out)
	if strings.Contains(s, " libx264 ") {
		return "libx264", nil
	}
	if strings.Contains(s, " libopenh264 ") {
		return "libopenh264", nil
	}
	return "", errors.New("ffmpeg lacks both libx264 and libopenh264")
}

// encodeRecording resamples timestamped frames at fixed fps on a canvas sized to the largest
// captured frame (so multi-window Flyout/satellite appearances are never clipped), composites
// the cursor track, and writes an H.264 MP4 plus an inline-friendly GIF preview.
func encodeRecording(ctx context.Context, frames []rawFrame, track *cursorTrack, scale float64, fps int, dark bool, mp4Path, gifPath string) (float64, error) {
	if len(frames) == 0 {
		return 0, errors.New("no frames captured")
	}
	encoder, err := detectH264Encoder(ctx)
	if err != nil {
		return 0, err
	}

	maxW, maxH := 0, 0
	for _, f := range frames {
		b := f.Img.Bounds()
		maxW = max(maxW, b.Dx())
		maxH = max(maxH, b.Dy())
	}
	// H.264 yuv420p requires even dimensions.
	evenW, evenH := (maxW+1)/2*2, (maxH+1)/2*2

	totalDur := frames[len(frames)-1].At + 0.5
	if totalDur < 1.2 {
		totalDur = 1.2
	}
	totalFrames := int(totalDur * float64(fps))
	bg := &image.Uniform{C: backdropColor(dark)}

	cmd := exec.CommandContext(ctx,
		"ffmpeg", "-v", "error", "-y",
		"-f", "rawvideo",
		"-pix_fmt", "rgba",
		"-s", fmt.Sprintf("%dx%d", evenW, evenH),
		"-r", strconv.Itoa(fps),
		"-i", "pipe:0",
		"-an",
		"-c:v", encoder,
		"-pix_fmt", "yuv420p",
		"-movflags", "+faststart",
		mp4Path,
	)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return 0, err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return 0, err
	}

	srcIdx := 0
	for i := range totalFrames {
		t := float64(i) / float64(fps)
		for srcIdx+1 < len(frames) && frames[srcIdx+1].At <= t {
			srcIdx++
		}
		src := frames[srcIdx].Img
		canvas := image.NewRGBA(image.Rect(0, 0, evenW, evenH))
		draw.Draw(canvas, canvas.Bounds(), bg, image.Point{}, draw.Src)
		draw.Draw(canvas, src.Bounds(), src, src.Bounds().Min, draw.Over)
		track.renderOverlay(canvas, t, scale)
		if _, err := stdin.Write(canvas.Pix); err != nil {
			_ = stdin.Close()
			_ = cmd.Wait()
			return 0, fmt.Errorf("write frame %d: %w (%s)", i, err, stderr.String())
		}
	}
	_ = stdin.Close()
	if err := cmd.Wait(); err != nil {
		return 0, fmt.Errorf("ffmpeg mp4 failed: %w (%s)", err, stderr.String())
	}

	// Generate a crisp inline GIF (12fps, max 880px wide) from the MP4 for GitHub PR comments.
	if gifPath != "" {
		gifCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
		defer cancel()
		gifFilter := "fps=12,scale='min(880,iw)':-1:flags=lanczos,split[s0][s1];[s0]palettegen=max_colors=128:stats_mode=diff[p];[s1][p]paletteuse=dither=bayer:bayer_scale=3"
		gifCmd := exec.CommandContext(gifCtx,
			"ffmpeg", "-v", "error", "-y",
			"-i", mp4Path,
			"-vf", gifFilter,
			"-loop", "0",
			gifPath,
		)
		if out, err := gifCmd.CombinedOutput(); err != nil {
			return totalDur, fmt.Errorf("ffmpeg gif failed: %w (%s)", err, string(out))
		}
	}

	return totalDur, nil
}
