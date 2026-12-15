package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"time"

	_ "modernc.org/sqlite"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/v1migration/testdata"
	"github.com/uniclipboard/unic/internal/v1migration/v1fixture"
)

type generateOutput struct {
	Variant        string   `json:"variant"`
	SourceDir      string   `json:"sourceDir"`
	DBPath         string   `json:"dbPath,omitempty"`
	SourceDBSha256 string   `json:"sourceDbSha256,omitempty"`
	ExpectedCount  int      `json:"expectedCount"`
	ExpectedFailed int      `json:"expectedFailed"`
	ExpectedTags   []string `json:"expectedTags,omitempty"`
}

func sha256File(path string) (string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

func fatal(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
	os.Exit(1)
}

func runGenerate(variant, outDir string) {
	if outDir == "" {
		fatal("-out is required")
	}
	if variant != "complete" && variant != "partial" && variant != "empty" {
		fatal("unsupported variant %q (want complete, partial, or empty)", variant)
	}
	absOut, err := filepath.Abs(outDir)
	if err != nil {
		fatal("resolve output: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(absOut), 0o700); err != nil {
		fatal("create parent: %v", err)
	}
	if err := os.Mkdir(absOut, 0o700); err != nil {
		fatal("fixture output must be a new directory: %v", err)
	}
	absOut, err = filepath.EvalSymlinks(absOut)
	if err != nil {
		fatal("resolve fixture: %v", err)
	}

	if variant == "empty" {
		b, _ := json.Marshal(generateOutput{
			Variant:       variant,
			SourceDir:     absOut,
			ExpectedCount: 0,
		})
		fmt.Println(string(b))
		return
	}

	root, dbPath, f, err := v1fixture.Build(absOut)
	if err != nil {
		fatal("v1fixture.Build: %v", err)
	}

	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		fatal("open sqlite: %v", err)
	}
	if variant == "complete" {
		if _, err := db.Exec(
			`INSERT INTO clipboard_snapshot_representation VALUES('rep-bad','event-bad','text/plain','text/plain',?,NULL,9)`,
			[]byte(f.Repaired),
		); err != nil {
			_ = db.Close()
			fatal("insert rep-bad: %v", err)
		}
	}

	now := time.Now().UnixMilli()
	// Keep readable text above the fold even on a small phone in grid mode.
	entries := []string{"entry-file", "entry-image", "entry-duplicate", "entry-text", "entry-bad", "entry-deleted"}
	for idx, id := range entries {
		ts := now - int64(len(entries)-idx)*60_000
		if _, err := db.Exec(
			`UPDATE clipboard_entry SET created_at_ms = ?, active_time_ms = ? WHERE entry_id = ?`,
			ts, ts+100, id,
		); err != nil {
			_ = db.Close()
			fatal("update timestamps for %s: %v", id, err)
		}
	}
	if err := db.Close(); err != nil {
		fatal("close sqlite: %v", err)
	}

	sum, err := sha256File(dbPath)
	if err != nil {
		fatal("hash db: %v", err)
	}

	expectedCount := 4
	expectedFailed := 1
	if variant == "complete" {
		expectedCount = 5
		expectedFailed = 0
	}
	out := generateOutput{
		Variant:        variant,
		SourceDir:      root,
		DBPath:         dbPath,
		SourceDBSha256: sum,
		ExpectedCount:  expectedCount,
		ExpectedFailed: expectedFailed,
		ExpectedTags:   []string{"标签", "unused"},
	}
	b, _ := json.Marshal(out)
	fmt.Println(string(b))
}

// Check the app-created store before engine.New can create a fresh empty one.
func checkPersistedCount(targetDir string, expectedCount int) {
	dbPath, err := filepath.Abs(filepath.Join(targetDir, "unic.db"))
	if err != nil {
		fatal("resolve target database: %v", err)
	}
	uri := url.URL{Scheme: "file", Path: dbPath, RawQuery: "mode=ro"}
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		fatal("open persisted database: %v", err)
	}
	defer func() { _ = db.Close() }()
	var count int
	if err := db.QueryRow("SELECT count(*) FROM clip_items").Scan(&count); err != nil {
		fatal("read persisted history: %v", err)
	}
	if count != expectedCount {
		fatal("persisted history count mismatch: got %d, want %d", count, expectedCount)
	}
}

func checkSetup(sourceDir, sourceDB, sourceSHA, targetDir string, expectedCount int) {
	if targetDir == "" {
		fatal("-target is required")
	}
	if expectedCount != 0 && expectedCount != 4 && expectedCount != 5 {
		fatal("-expected-count must be 0, 4 or 5")
	}

	markerRaw, err := os.ReadFile(filepath.Join(targetDir, "mobile-setup.json"))
	if err != nil {
		fatal("read mobile-setup.json: %v", err)
	}
	var marker struct {
		Complete   bool   `json:"complete"`
		Source     string `json:"source"`
		SourceKind string `json:"source_kind"`
	}
	if err := json.Unmarshal(markerRaw, &marker); err != nil {
		fatal("parse mobile-setup.json: %v", err)
	}
	if !marker.Complete {
		fatal("mobile-setup.json complete=false, expected true after entering history")
	}

	if expectedCount == 0 {
		if marker.Source != "" || marker.SourceKind != "" || sourceDir != "" || sourceDB != "" || sourceSHA != "" {
			fatal("clean install must not have a migration source")
		}
		return
	}
	if marker.SourceKind != "v1_vault" || sourceDir == "" || marker.Source != sourceDir {
		fatal("expected setup to retain the exact v1 vault source")
	}
	if sourceDB == "" || sourceSHA == "" {
		fatal("-source-db and -source-sha are required for migration verification")
	}
	afterSHA, err := sha256File(sourceDB)
	if err != nil {
		fatal("read source DB for read-only check: %v", err)
	}
	if afterSHA != sourceSHA {
		fatal("source DB modified during migration: before=%s after=%s", sourceSHA, afterSHA)
	}
}

type partData struct {
	mime string
	data []byte
}

func readAllParts(ctx context.Context, eng *engine.Engine, id engineapi.HistoryID) []partData {
	h, err := eng.RetainHistoryContent(ctx, id)
	if err != nil {
		fatal("RetainHistoryContent(%s): %v", id, err)
	}
	defer func() { _ = eng.ReleaseContent(ctx, h.LeaseID) }()
	if len(h.Content.Parts) == 0 {
		fatal("no content parts for %s", id)
	}
	parts := make([]partData, 0, len(h.Content.Parts))
	for _, part := range h.Content.Parts {
		rd, err := eng.ReadContent(ctx, h.LeaseID, part.ID)
		if err != nil {
			fatal("ReadContent(%s/%s): %v", id, part.ID, err)
		}
		data, rerr := io.ReadAll(rd)
		_ = rd.Close()
		if rerr != nil {
			fatal("ReadAll(%s/%s): %v", id, part.ID, rerr)
		}
		parts = append(parts, partData{mime: part.MIME, data: data})
	}
	return parts
}

// Each ordinary text record must carry its own HTML representation.
// The repaired row is plain text only.
func checkText(parts []partData) (repaired bool) {
	if len(parts) == 1 && parts[0].mime == "text/plain" && string(parts[0].data) == "recovered" {
		return true
	}
	var plain, html bool
	for _, part := range parts {
		switch part.mime {
		case "text/plain":
			plain = string(part.data) == "fixture text"
		case "text/html":
			html = string(part.data) == "<b>fixture text</b>"
		}
	}
	if len(parts) != 2 || !plain || !html {
		fatal("unexpected migrated text representations")
	}
	return false
}

func checkMigratedRecords(ctx context.Context, eng *engine.Engine, items []engineapi.HistoryItem) {
	tags, err := eng.ListHistoryTags(ctx)
	if err != nil {
		fatal("ListHistoryTags: %v", err)
	}
	if !slices.Contains(tags, "标签") || !slices.Contains(tags, "unused") {
		fatal("missing expected migrated tags")
	}

	wantPixel, err := testdata.Files.ReadFile("pixel.png")
	if err != nil {
		fatal("read pixel.png: %v", err)
	}
	wantFile := []byte("binary\x00fixture")

	var texts, tagged, repaired, images, files int
	for _, item := range items {
		if item.Origin.Kind != engineapi.OriginKindMigration {
			fatal("unexpected origin kind on %s", item.ID)
		}
		parts := readAllParts(ctx, eng, item.ID)
		switch item.Kind {
		case engineapi.HistoryText:
			if checkText(parts) {
				repaired++
				continue
			}
			texts++
			if slices.Contains(item.Tags, "标签") {
				tagged++
			}
		case engineapi.HistoryImage:
			images++
			if len(parts) != 1 || !bytes.Equal(parts[0].data, wantPixel) {
				fatal("image bytes mismatch")
			}
		case engineapi.HistoryFiles:
			files++
			if len(parts) != 1 || !bytes.Equal(parts[0].data, wantFile) {
				fatal("file bytes mismatch")
			}
		default:
			fatal("unexpected migrated item kind %q", item.Kind)
		}
	}
	if texts != 2 || tagged != 1 || repaired != len(items)-4 || images != 1 || files != 1 {
		fatal("item breakdown mismatch: texts=%d tagged=%d repaired=%d images=%d files=%d", texts, tagged, repaired, images, files)
	}
}

func runVerify(sourceDir, sourceDB, sourceSHA, targetDir string, expectedCount int) {
	checkSetup(sourceDir, sourceDB, sourceSHA, targetDir, expectedCount)
	checkPersistedCount(targetDir, expectedCount)

	ctx := context.Background()
	settings := engine.DefaultSettings()
	settings.History.AutoCleanup = false
	settings.Sync.Enabled = false

	eng, err := engine.New(ctx, engine.Options{
		DataDir:       targetDir,
		MigrationMode: true,
		Settings:      settings,
	})
	if err != nil {
		fatal("engine.New verify target: %v", err)
	}

	page, err := eng.ListHistory(ctx, engineapi.ListHistoryRequest{Limit: 50})
	if err != nil {
		fatal("ListHistory: %v", err)
	}
	if len(page.Items) != expectedCount {
		fatal("history count mismatch: got %d, want %d", len(page.Items), expectedCount)
	}

	if expectedCount > 0 {
		checkMigratedRecords(ctx, eng, page.Items)
	}
	if err := eng.Close(ctx); err != nil {
		fatal("close verified engine: %v", err)
	}

	res, _ := json.Marshal(map[string]any{
		"ok":             true,
		"verifiedCount":  len(page.Items),
		"sourceVerified": expectedCount > 0,
	})
	fmt.Println(string(res))
}

func main() {
	mode := flag.String("mode", "generate", "generate or verify")
	variant := flag.String("variant", "complete", "complete, partial, or empty")
	outDir := flag.String("out", "", "output fixture directory")
	sourceDir := flag.String("source", "", "original on-device v1 source directory recorded by setup")
	sourceDB := flag.String("source-db", "", "host path to the detached v1 profile.sqlite")
	sourceSHA := flag.String("source-sha", "", "expected sha256 of v1 profile.sqlite")
	targetDir := flag.String("target", "", "migrated v2 target data directory")
	expectedCount := flag.Int("expected-count", -1, "expected migrated history record count")
	flag.Parse()

	switch *mode {
	case "generate":
		runGenerate(*variant, *outDir)
	case "verify":
		runVerify(*sourceDir, *sourceDB, *sourceSHA, *targetDir, *expectedCount)
	default:
		fatal("unknown -mode %q", *mode)
	}
}
