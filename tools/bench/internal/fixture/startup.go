package fixture

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/clip"
	api "github.com/uniclipboard/unic/internal/localapi"
)

func seedStartupHistory(ctx context.Context, p *Profile, fixtureDir string, manifest *Manifest, res *SeedResult) error {
	spec, err := SpecForPreset(PresetStartup10K)
	if err != nil {
		return err
	}
	if len(manifest.Texts) != spec.TextCount || len(manifest.Images) != spec.ImageCount ||
		len(manifest.Files) != 0 || manifest.Texts[len(manifest.Texts)-1].Content != StartupHistoryMarker {
		return fmt.Errorf("startup corpus requires %d texts (ending with the startup marker) and %d images", spec.TextCount, spec.ImageCount)
	}

	client := api.NewClient(p.SocketPath)
	submit := func(kind string, index int, part clip.Part) error {
		// The service retains up to 1024 submission receipts per process.
		// Use a fresh service generation for each batch of 1000 records.
		n := res.SeededTexts + res.SeededImages
		if n != 0 && n%1000 == 0 {
			if _, err := p.RestartDaemon(ctx); err != nil {
				return fmt.Errorf("restart seeding service after %d records: %w", n, err)
			}
			client = api.NewClient(p.SocketPath)
		}
		request, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		out, err := client.Submit(request, api.SubmitInput{
			RequestID: fmt.Sprintf("bench-startup-%s-%d", kind, index),
			Snapshot:  clip.Snapshot{Parts: []clip.Part{part}},
		})
		if err != nil {
			return fmt.Errorf("seed %s %d: %w", kind, index, err)
		}
		if out.Phase != engineapi.SubmissionCommitted || out.HistoryID == "" {
			return fmt.Errorf("seed %s %d: submission did not commit a history record (phase %q)", kind, index, out.Phase)
		}
		return nil
	}

	// Interleave the last texts with the images so the first page contains both.
	imageStart := len(manifest.Texts) - len(manifest.Images)
	for i, item := range manifest.Texts {
		if i >= imageStart {
			img := manifest.Images[i-imageStart]
			data, err := os.ReadFile(filepath.Join(fixtureDir, filepath.FromSlash(img.RelativePath)))
			if err != nil {
				return fmt.Errorf("read seed image %d: %w", img.Index, err)
			}
			if err := submit("image", img.Index, clip.Part{Format: clip.PNG, Data: data}); err != nil {
				return err
			}
			res.SeededImages++
		}
		if err := submit("text", item.Index, clip.Part{Format: clip.Text, Data: []byte(item.Content)}); err != nil {
			return err
		}
		res.SeededTexts++
	}

	out, err := client.CountHistorySearches(ctx, engine.HistorySearchCountsRequest{Queries: []engineapi.HistorySearchQuery{
		{},
		{Types: []engineapi.HistorySearchType{"text"}},
		{Types: []engineapi.HistorySearchType{"image"}},
	}})
	if err != nil {
		return fmt.Errorf("verify startup history counts: %w", err)
	}
	expected := []uint64{uint64(manifest.ExpectedCount()), uint64(spec.TextCount), uint64(spec.ImageCount)}
	if !slices.Equal(out.Counts, expected) {
		return fmt.Errorf("startup history count mismatch (total, text, image): got %v, want %v", out.Counts, expected)
	}
	res.HistoryCount = int(out.Counts[0])
	return nil
}
