// Package historyimport coordinates a user-requested, offline history import.
// It never gives an importer access to the destination database.
package historyimport

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"hash"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/uniclipboard/unic/engine"
	config "github.com/uniclipboard/unic/internal/localconfig"
	"github.com/uniclipboard/unic/internal/pluginproc"
	"github.com/uniclipboard/unic/internal/servicelaunch"
	"github.com/uniclipboard/unic/internal/wire"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/sourceapp"
)

const (
	PolicyPreserve = "preserve"
	PolicyCurrent  = "current"
)

var (
	ErrPreviewChanged = errors.New("import preview changed; review it again")
	ErrTargetClose    = errors.New("cannot confirm import target closure")
)

// Selection contains one explicit source and an already initialized target.
// SourcePath is never included in a returned error or report.
type Selection struct {
	TargetDir  string
	PluginID   string
	SourcePath string
}

type Preview struct {
	Total            int64 `json:"total"`
	Ready            int64 `json:"ready"`
	AlreadyImported  int64 `json:"already_imported"`
	Unsupported      int64 `json:"unsupported"`
	Missing          int64 `json:"missing"`
	Changed          int64 `json:"changed"`
	Oversized        int64 `json:"oversized"`
	Files            int64 `json:"files"`
	Bytes            int64 `json:"bytes"`
	AgeRemoval       int64 `json:"age_removal"`
	CountRemoval     int64 `json:"count_removal"`
	CapacityIncrease int64 `json:"capacity_increase"`
	AutoCleanup      bool  `json:"auto_cleanup"`
	RetentionDays    int   `json:"retention_days"`
	MaxItems         int   `json:"max_items"`
}

type Progress struct {
	Processed int64 `json:"processed"`
	Total     int64 `json:"total"`
	Imported  int64 `json:"imported"`
	Skipped   int64 `json:"skipped"`
	Verifying bool  `json:"verifying"`
}

type Report struct {
	Status          string `json:"status"`
	Total           int64  `json:"total"`
	Imported        int64  `json:"imported"`
	AlreadyImported int64  `json:"already_imported"`
	Unsupported     int64  `json:"unsupported"`
	Missing         int64  `json:"missing"`
	Changed         int64  `json:"changed"`
	Oversized       int64  `json:"oversized"`
	Failed          int64  `json:"failed"`
	Verified        int64  `json:"verified"`
	RemovedByPolicy int64  `json:"removed_by_policy"`
}

// Session holds the destination lock while the user reviews the preview.
// The caller must close it when the import flow closes or is cancelled.
type Session struct {
	opMu        sync.Mutex
	selection   Selection
	workDir     string
	journalDir  string
	journalPath string
	source      string
	importer    plugin.Importer
	target      *engine.Engine
	unlock      func()
	config      *config.Manager
	revision    string
	preview     Preview
	copyFiles   bool
	scanned     bool
	started     bool
	closed      bool
}

func Open(ctx context.Context, in Selection) (result *Session, err error) {
	if ctx == nil || in.TargetDir == "" || in.PluginID == "" || in.SourcePath == "" {
		return nil, errors.New("invalid history import selection")
	}
	selection, err := resolveSelection(in)
	if err != nil {
		return nil, err
	}
	unlock, err := servicelaunch.LockContext(ctx, selection.TargetDir)
	if err != nil {
		return nil, errors.New("cannot acquire profile transition lock")
	}
	s := &Session{selection: selection, unlock: unlock}
	ready := false
	defer func() {
		if !ready {
			if closeErr := s.Close(); closeErr != nil {
				if errors.Is(closeErr, ErrTargetClose) {
					err = ErrTargetClose
				} else {
					err = errors.New("cannot clean private import directory")
				}
			}
			result = nil
		}
	}()
	if err := s.prepare(ctx); err != nil {
		return nil, err
	}
	ready = true
	return s, nil
}

func resolveSelection(in Selection) (Selection, error) {
	targetDir, err := filepath.Abs(in.TargetDir)
	if err != nil {
		return Selection{}, errors.New("cannot locate import target")
	}
	targetDir, err = filepath.EvalSymlinks(targetDir)
	if err != nil {
		return Selection{}, errors.New("cannot locate import target")
	}
	sourcePath, err := filepath.Abs(in.SourcePath)
	if err != nil {
		return Selection{}, errors.New("cannot locate import source")
	}
	sourcePath, err = filepath.EvalSymlinks(sourcePath)
	if err != nil {
		return Selection{}, errors.New("cannot locate import source")
	}
	if rel, relErr := filepath.Rel(targetDir, sourcePath); relErr == nil &&
		(rel == "." || rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))) {
		return Selection{}, errors.New("import source overlaps target profile")
	}
	in.TargetDir, in.SourcePath = targetDir, sourcePath
	return in, nil
}

func (s *Session) prepare(ctx context.Context) error {
	targetDir, in := s.selection.TargetDir, s.selection
	var err error
	s.config, err = config.Open(filepath.Join(targetDir, "config.toml"), nil)
	if err != nil {
		return errors.New("cannot read target configuration")
	}
	s.revision = s.config.State().Revision
	cfg := s.config.Current()
	s.target, err = engine.New(ctx, engine.Options{DataDir: targetDir, MigrationMode: true, Settings: offlineSettings(cfg), History: cfg.HistoryOptions()})
	if err != nil {
		return err
	}
	s.workDir, err = privateWorkDir("run-")
	if err != nil {
		return errors.New("cannot prepare private import directory")
	}
	s.journalDir, err = privateWorkDir("verify-")
	if err != nil {
		return errors.New("cannot prepare private import directory")
	}
	s.importer, err = pluginproc.NewInstalledImporter(filepath.Join(targetDir, "plugins", "lua"), in.PluginID, s.workDir)
	if err != nil {
		return errors.New("cannot load installed importer")
	}
	if err = s.importer.Init(ctx, nil, nil); err != nil {
		return errors.New("cannot initialize importer")
	}
	if err = s.importer.Start(ctx); err != nil {
		return errors.New("cannot start importer")
	}
	sourcePreview, openErr := s.importer.OpenImport(ctx, plugin.ImportOpen{SourcePath: in.SourcePath, WorkDir: s.workDir})
	if openErr != nil {
		return errors.New("cannot open import source")
	}
	sum := sha256.Sum256([]byte(in.PluginID + "\x00" + sourcePreview.SourceID))
	s.source = in.PluginID + ":" + hex.EncodeToString(sum[:])
	s.preview.Total = sourcePreview.Total
	return nil
}

// Preview scans only metadata. It may be called again when CopyFiles changes.
func (s *Session) Preview(ctx context.Context, copyFiles bool) (Preview, error) {
	if s == nil {
		return Preview{}, errors.New("import session is closed")
	}
	s.opMu.Lock()
	defer s.opMu.Unlock()
	if s.closed || s.started {
		return Preview{}, errors.New("import session is closed")
	}
	if s.scanned && s.copyFiles == copyFiles {
		return s.preview, nil
	}
	cfg := s.config.Current()
	out := Preview{Total: s.preview.Total, AutoCleanup: cfg.History.AutoCleanup, RetentionDays: cfg.History.RetentionDays, MaxItems: cfg.History.MaxItems}
	var cutoff int64
	if cfg.History.RetentionDays > 0 {
		cutoff = time.Now().Add(-time.Duration(cfg.History.RetentionDays) * 24 * time.Hour).UnixMilli()
	}
	existingCount, existingBytes, countErr := targetTotals(ctx, s.target, cfg.History.ExcludedTags, cutoff)
	if countErr != nil {
		return Preview{}, countErr
	}
	if err := s.scanPreview(ctx, copyFiles, cfg.History, cutoff, &out, &existingCount); err != nil {
		return Preview{}, err
	}
	if cfg.History.AutoCleanup && cfg.History.MaxItems > 0 && existingCount > int64(cfg.History.MaxItems) {
		out.CountRemoval = existingCount - int64(cfg.History.MaxItems)
	}
	if out.Bytes > 0 && existingBytes <= int64(^uint64(0)>>1)-out.Bytes {
		required := existingBytes + out.Bytes
		if required > int64(cfg.History.MaxBytes) {
			out.CapacityIncrease = required - int64(cfg.History.MaxBytes)
		}
	}
	s.preview, s.copyFiles, s.scanned = out, copyFiles, true
	return out, nil
}

func (s *Session) scanPreview(ctx context.Context, copyFiles bool, history config.History, cutoff int64, out *Preview, existingCount *int64) error {
	cursor := ""
	var count int64
	for {
		record, err := s.importer.NextImport(ctx, plugin.ImportNext{Cursor: cursor, CopyFiles: copyFiles})
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return errors.New("cannot scan import source")
		}
		if record.Done {
			break
		}
		count++
		cursor = record.NextCursor
		switch record.Status {
		case plugin.ImportReady:
			if err := s.addReadyPreview(ctx, record, history, cutoff, out, existingCount); err != nil {
				return err
			}
		case plugin.ImportUnsupported:
			out.Unsupported++
		case plugin.ImportMissing:
			out.Missing++
		case plugin.ImportChanged:
			out.Changed++
		case plugin.ImportOversized:
			out.Oversized++
		default:
			return errors.New("invalid import source status")
		}
	}
	if count != out.Total {
		return errors.New("import source count changed")
	}
	return nil
}

func (s *Session) addReadyPreview(ctx context.Context, record plugin.ImportRecord, history config.History, cutoff int64, out *Preview, existingCount *int64) error {
	_, known, err := s.target.LookupHistoryImport(ctx, s.source, record.RecordID)
	if err != nil {
		return err
	}
	if known {
		out.AlreadyImported++
		return nil
	}
	out.Ready++
	for _, part := range record.Parts {
		if part.Size > 0 && out.Bytes > int64(^uint64(0)>>1)-part.Size {
			return errors.New("import source is too large")
		}
		out.Bytes += part.Size
		if part.Kind == "file" {
			out.Files++
		}
	}
	if history.AutoCleanup && !excluded(record.Tags, history.ExcludedTags) {
		if history.RetentionDays > 0 && record.CreatedAtMs <= cutoff {
			out.AgeRemoval++
		} else {
			(*existingCount)++
		}
	}
	return nil
}

// Import writes each supported new record, then reopens the destination under
// its normal cleanup policy and verifies retained content.
func (s *Session) Import(ctx context.Context, policy string, copyFiles bool, onProgress func(Progress)) (report Report, err error) {
	if s == nil {
		return Report{}, errors.New("review the import preview first")
	}
	s.opMu.Lock()
	defer s.opMu.Unlock()
	if s.closed || s.started || !s.scanned || copyFiles != s.copyFiles {
		return Report{}, errors.New("review the import preview first")
	}
	if policy != PolicyPreserve && policy != PolicyCurrent {
		return Report{}, errors.New("invalid history retention choice")
	}
	if err := s.config.Reload(); err != nil || s.config.State().Revision != s.revision {
		return Report{}, ErrPreviewChanged
	}
	if err := checkTargetSpace(s.selection.TargetDir, s.preview.Bytes); err != nil {
		return Report{}, err
	}
	s.started = true
	defer func() {
		if cleanupErr := s.releaseSource(); cleanupErr != nil && err == nil {
			report.Status = "failed"
			err = errors.New("cannot clean private import directory")
		}
	}()
	if err := s.configureImportPolicy(policy); err != nil {
		return Report{}, err
	}
	report.Total = s.preview.Total
	journal, err := os.CreateTemp(s.journalDir, "verify-")
	if err != nil {
		return Report{}, errors.New("cannot prepare import verification")
	}
	s.journalPath = journal.Name()
	enc := json.NewEncoder(journal)
	var processed int64
	emit := func(verifying bool) {
		if onProgress != nil {
			onProgress(Progress{Processed: processed, Total: report.Total, Imported: report.Imported,
				Skipped: report.AlreadyImported + report.Unsupported + report.Missing + report.Changed + report.Oversized + report.Failed, Verifying: verifying})
		}
	}
	err = s.scanImport(ctx, copyFiles, enc, &report, &processed, emit)
	err = s.finishImportWrites(journal, &report, err)
	if err != nil || report.Status == "cancelled" {
		return report, err
	}
	err = s.verifyImport(ctx, policy, &report, emit)
	return report, err
}

func (s *Session) configureImportPolicy(policy string) error {
	if policy != PolicyPreserve || !s.config.Current().History.AutoCleanup {
		return nil
	}
	raw, err := config.Set(s.config.Current(), "history.auto_cleanup", "false")
	if err != nil {
		return errors.New("cannot prepare import retention policy")
	}
	if _, err := s.config.Replace(s.revision, raw); err != nil {
		return errors.New("cannot save import retention policy")
	}
	return nil
}

func (s *Session) scanImport(ctx context.Context, copyFiles bool, enc *json.Encoder, report *Report, processed *int64, emit func(bool)) error {
	cursor := ""
	var scanErr error
	for {
		if ctx.Err() != nil {
			report.Status = "cancelled"
			break
		}
		record, nextErr := s.importer.NextImport(ctx, plugin.ImportNext{Cursor: cursor, IncludeContent: true, CopyFiles: copyFiles})
		if nextErr != nil {
			if ctx.Err() != nil {
				report.Status = "cancelled"
				break
			}
			report.Status = "failed"
			scanErr = errors.New("cannot read import source")
			break
		}
		if record.Done {
			break
		}
		(*processed)++
		cursor = record.NextCursor
		if err := s.importRecord(ctx, record, enc, report); err != nil {
			report.Status = "failed"
			return err
		}
		emit(false)
	}
	return scanErr
}

func (s *Session) importRecord(ctx context.Context, record plugin.ImportRecord, enc *json.Encoder, report *Report) error {
	if record.Status != plugin.ImportReady {
		switch record.Status {
		case plugin.ImportUnsupported:
			report.Unsupported++
		case plugin.ImportMissing:
			report.Missing++
		case plugin.ImportChanged:
			report.Changed++
		case plugin.ImportOversized:
			report.Oversized++
		}
		return nil
	}
	_, known, err := s.target.LookupHistoryImport(ctx, s.source, record.RecordID)
	if err != nil {
		closeParts(record.Parts)
		return err
	}
	if known {
		closeParts(record.Parts)
		report.AlreadyImported++
		return nil
	}
	input, expected, hashes := makeInput(record)
	result, importErr := s.target.ImportHistory(ctx, engine.HistoryImportRequest{
		Source: s.source, RecordID: record.RecordID, CreatedAtMs: record.CreatedAtMs,
		UpdatedAtMs: record.UpdatedAtMs, Tags: record.Tags, Content: input,
	})
	closeParts(record.Parts)
	if importErr != nil {
		report.Failed++
	} else {
		for i := range expected.Parts {
			expected.Parts[i].SHA256 = hex.EncodeToString(hashes[i].Sum(nil))
		}
		expected.HistoryID = result.HistoryID
		if err := enc.Encode(expected); err != nil {
			return errors.New("cannot record import verification")
		}
		report.Imported++
	}
	return nil
}

func (s *Session) finishImportWrites(journal *os.File, report *Report, err error) error {
	if syncErr := journal.Sync(); err == nil && syncErr != nil {
		err = errors.New("cannot finish import verification")
		report.Status = "failed"
	}
	if closeErr := journal.Close(); err == nil && closeErr != nil {
		err = errors.New("cannot finish import verification")
		report.Status = "failed"
	}
	if s.target != nil {
		if closeErr := s.target.Close(context.Background()); closeErr != nil {
			err = errors.Join(err, ErrTargetClose)
			report.Status = "failed"
		} else {
			s.target = nil
		}
	}
	return err
}

func (s *Session) verifyImport(ctx context.Context, policy string, report *Report, emit func(bool)) (err error) {
	emit(true)
	cfg := s.config.Current()
	verifiedTarget, openErr := engine.New(ctx, engine.Options{DataDir: s.selection.TargetDir, Settings: offlineSettings(cfg), History: cfg.HistoryOptions()})
	if openErr != nil {
		if ctx.Err() != nil {
			report.Status = "cancelled"
			return nil
		}
		report.Status = "failed"
		return errors.New("cannot reopen imported history")
	}
	s.target = verifiedTarget
	defer func() {
		if closeErr := verifiedTarget.Close(context.Background()); closeErr != nil {
			report.Status = "failed"
			err = errors.Join(err, ErrTargetClose)
		} else {
			s.target = nil
		}
	}()
	if verifyErr := verifyJournal(ctx, verifiedTarget, s.journalPath, policy, cfg.History, s.preview, report); verifyErr != nil {
		if ctx.Err() != nil {
			report.Status = "cancelled"
			return
		}
		report.Status = "failed"
		return verifyErr
	}
	if report.Failed > 0 || report.Unsupported > 0 || report.Missing > 0 || report.Changed > 0 || report.Oversized > 0 {
		report.Status = "partial"
	} else {
		report.Status = "complete"
	}
	emit(false)
	return nil
}

func (s *Session) Close() error {
	if s == nil {
		return nil
	}
	s.opMu.Lock()
	defer s.opMu.Unlock()
	s.closed = true
	sourceErr := s.releaseSource()
	if s.target != nil {
		if err := s.target.Close(context.Background()); err != nil {
			return ErrTargetClose
		}
		s.target = nil
	}
	if s.unlock != nil {
		s.unlock()
		s.unlock = nil
	}
	if s.journalDir != "" {
		if err := os.RemoveAll(s.journalDir); err != nil {
			return errors.New("cannot clean private import directory")
		}
		s.journalDir = ""
	}
	return sourceErr
}

func (s *Session) releaseSource() error {
	if s.importer != nil {
		_ = s.importer.CloseImport(context.Background())
		_ = s.importer.Close(context.Background())
		s.importer = nil
	}
	if s.workDir == "" {
		return nil
	}
	err := os.RemoveAll(s.workDir)
	if err == nil {
		s.workDir = ""
		return nil
	}
	return errors.New("cannot clean private import directory")
}

type verification struct {
	HistoryID         engine.HistoryID       `json:"history_id"`
	CreatedAtMs       int64                  `json:"created_at_ms"`
	UpdatedAtMs       int64                  `json:"updated_at_ms"`
	Tags              []string               `json:"tags,omitempty"`
	SourceApplication *sourceapp.Application `json:"source_application,omitempty"`
	Parts             []verifyPart           `json:"parts"`
}

type verifyPart struct {
	Kind   string `json:"kind"`
	MIME   string `json:"mime"`
	Name   string `json:"name,omitempty"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

func makeInput(record plugin.ImportRecord) (engine.ContentInput, verification, []hash.Hash) {
	out := engine.ContentInput{SourceApplication: record.SourceApplication}
	expected := verification{CreatedAtMs: record.CreatedAtMs, UpdatedAtMs: record.UpdatedAtMs,
		Tags: slices.Clone(record.Tags), SourceApplication: record.SourceApplication.Clone()}
	slices.Sort(expected.Tags)
	expected.Tags = slices.Compact(expected.Tags)
	hashes := make([]hash.Hash, 0, len(record.Parts))
	for _, kind := range []string{"rep", "file"} {
		for _, part := range record.Parts {
			if part.Kind != kind {
				continue
			}
			h := sha256.New()
			hashes = append(hashes, h)
			want := verifyPart{Kind: part.Kind, MIME: part.MIME, Name: part.Name, Size: part.Size}
			if kind == "rep" {
				want.MIME = strings.ToLower(strings.TrimSpace(part.MIME))
			} else {
				want.Name = wire.SafeName(part.Name)
			}
			expected.Parts = append(expected.Parts, want)
			reader := io.TeeReader(part.Reader, h)
			if part.Kind == "file" {
				out.Files = append(out.Files, engine.FileInput{Name: part.Name, MIME: part.MIME, Size: part.Size, Reader: reader})
			} else {
				out.Representations = append(out.Representations, engine.RepresentationInput{MIME: part.MIME, Size: part.Size, Reader: reader})
			}
		}
	}
	return out, expected, hashes
}

func closeParts(parts []plugin.ImportPart) {
	for _, part := range parts {
		if part.Reader != nil {
			_ = part.Reader.Close()
		}
	}
}

func verifyJournal(ctx context.Context, target *engine.Engine, path, policy string, cleanup config.History, preview Preview, report *Report) error {
	f, err := os.Open(path)
	if err != nil {
		return errors.New("cannot read import verification")
	}
	defer func() { _ = f.Close() }()
	dec := json.NewDecoder(f)
	var checked int64
	removalBudget := preview.AgeRemoval + preview.CountRemoval
	for {
		var record verification
		if err := dec.Decode(&record); errors.Is(err, io.EOF) {
			if checked != report.Imported {
				return errors.New("import verification journal is incomplete")
			}
			return nil
		} else if err != nil {
			return errors.New("cannot decode import verification")
		}
		checked++
		item, getErr := target.GetItem(ctx, record.HistoryID)
		if getErr != nil {
			var engineErr *engine.Error
			if policy == PolicyCurrent && cleanup.AutoCleanup && removalBudget > 0 &&
				!excluded(record.Tags, cleanup.ExcludedTags) &&
				(preview.AgeRemoval > 0 && cleanup.RetentionDays > 0 &&
					record.CreatedAtMs <= time.Now().Add(-time.Duration(cleanup.RetentionDays)*24*time.Hour).UnixMilli() ||
					preview.CountRemoval > 0 && cleanup.MaxItems > 0) &&
				errors.As(getErr, &engineErr) && engineErr.Code == engine.CodeNotFound {
				report.RemovedByPolicy++
				removalBudget--
				continue
			}
			return errors.New("imported history was not retained")
		}
		if item.CreatedAtMs != record.CreatedAtMs || item.UpdatedAtMs != record.UpdatedAtMs ||
			!slices.Equal(item.Tags, record.Tags) || !reflect.DeepEqual(item.SourceApplication, record.SourceApplication) {
			return errors.New("imported history metadata differs")
		}
		lease, leaseErr := target.RetainHistoryContent(ctx, record.HistoryID)
		if leaseErr != nil {
			return errors.New("cannot read imported history")
		}
		verifyErr := verifyContent(ctx, target, lease, record.Parts)
		_ = target.ReleaseContent(context.Background(), lease.LeaseID)
		if verifyErr != nil {
			return verifyErr
		}
		report.Verified++
	}
}

func verifyContent(ctx context.Context, target *engine.Engine, lease engine.ContentHandle, expected []verifyPart) error {
	if len(lease.Content.Parts) != len(expected) {
		return errors.New("imported content has different parts")
	}
	for i, part := range lease.Content.Parts {
		want := expected[i]
		kind := "rep"
		if part.Kind == engine.PartFile {
			kind = "file"
		}
		if kind != want.Kind || part.MIME != want.MIME || part.Name != want.Name || part.Size != want.Size {
			return errors.New("imported content metadata differs")
		}
		reader, err := target.ReadContent(ctx, lease.LeaseID, part.ID)
		if err != nil {
			return errors.New("cannot read imported content")
		}
		h := sha256.New()
		n, copyErr := io.Copy(h, reader)
		_ = reader.Close()
		if copyErr != nil || n != want.Size || hex.EncodeToString(h.Sum(nil)) != want.SHA256 {
			return errors.New("imported content differs")
		}
	}
	return nil
}

func targetTotals(ctx context.Context, target *engine.Engine, excludedTags []string, cutoff int64) (count, bytes int64, err error) {
	cursor := ""
	for {
		page, pageErr := target.ListHistory(ctx, engine.ListHistoryRequest{Limit: 200, Cursor: cursor})
		if pageErr != nil {
			return 0, 0, pageErr
		}
		for _, item := range page.Items {
			if !excluded(item.Tags, excludedTags) && (cutoff == 0 || item.CreatedAtMs > cutoff) {
				count++
			}
			lease, leaseErr := target.RetainHistoryContent(ctx, item.ID)
			if leaseErr != nil {
				return 0, 0, errors.New("cannot inspect target history capacity")
			}
			for _, part := range lease.Content.Parts {
				if !part.Referenced && part.Size > 0 {
					if bytes > int64(^uint64(0)>>1)-part.Size {
						_ = target.ReleaseContent(context.Background(), lease.LeaseID)
						return 0, 0, errors.New("target history is too large")
					}
					bytes += part.Size
				}
			}
			_ = target.ReleaseContent(context.Background(), lease.LeaseID)
		}
		if page.NextCursor == "" {
			return count, bytes, nil
		}
		cursor = page.NextCursor
	}
}

func excluded(tags, excludedTags []string) bool {
	for _, tag := range tags {
		if slices.Contains(excludedTags, tag) {
			return true
		}
	}
	return false
}

func offlineSettings(cfg config.Config) engine.Settings {
	settings := cfg.Settings()
	// The offline Engine does not assemble sync backends. Keep every local
	// history and content setting, but omit policies for absent live backends.
	settings.BackendPolicies = nil
	return settings
}

func privateWorkDir(prefix string) (string, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	root := filepath.Join(cache, "UniClipboard", "import-work")
	if err := os.MkdirAll(root, 0o700); err != nil {
		return "", err
	}
	info, err := os.Lstat(root)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("invalid private import directory")
	}
	if err := os.Chmod(root, 0o700); err != nil {
		return "", err
	}
	if entries, readErr := os.ReadDir(root); readErr == nil {
		for _, entry := range entries {
			if !entry.IsDir() || !strings.HasPrefix(entry.Name(), "run-") && !strings.HasPrefix(entry.Name(), "verify-") {
				continue
			}
			info, infoErr := entry.Info()
			if infoErr == nil && time.Since(info.ModTime()) > 7*24*time.Hour {
				_ = os.RemoveAll(filepath.Join(root, entry.Name()))
			}
		}
	}
	dir, err := os.MkdirTemp(root, prefix)
	if err != nil {
		return "", err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		_ = os.RemoveAll(dir)
		return "", err
	}
	return dir, nil
}
