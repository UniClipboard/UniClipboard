package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopprocess"
	"github.com/uniclipboard/unic/app/desktop/internal/i18n"
	"github.com/uniclipboard/unic/app/desktop/internal/importui"
	"github.com/uniclipboard/unic/internal/historyimport"
	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/settings"
)

// The view thread owns the model and transitions. Session transfer is guarded
// so application shutdown can release a session even before a queued UI update.
type historyImportFlow struct {
	model         importui.Model
	sourcePath    string
	preview       historyimport.Preview
	progress      chan historyimport.Progress
	cancel        context.CancelFunc
	paused        bool
	closing       bool
	cleanupFailed bool

	mu      sync.Mutex
	session *historyimport.Session
}

func (f *historyImportFlow) setSession(session *historyimport.Session) {
	f.mu.Lock()
	f.session = session
	f.mu.Unlock()
}

func (f *historyImportFlow) getSession() *historyimport.Session {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.session
}

func (f *historyImportFlow) takeSession() *historyimport.Session {
	f.mu.Lock()
	defer f.mu.Unlock()
	session := f.session
	f.session = nil
	return session
}

func (f *historyImportFlow) closeSession() error {
	session := f.getSession()
	if session == nil {
		return nil
	}
	if err := session.Close(); err != nil {
		return err
	}
	f.mu.Lock()
	if f.session == session {
		f.session = nil
	}
	f.mu.Unlock()
	return nil
}

func (s *desktopSession) importMessage(key string) string {
	return i18n.Translate(s.currentLanguage(), key)
}

func (s *desktopSession) invalidateImport() {
	if s.g != nil && s.g.win != nil {
		s.g.win.Invalidate()
	}
}

func (s *desktopSession) showHistoryImportCleanupError(f *historyImportFlow) {
	if s.historyImport != f {
		return
	}
	// Close has released the destination lock and retained cleanup state.
	// Keep the result visible so the user can retry removing private files.
	f.cancel = nil
	f.closing = false
	f.cleanupFailed = true
	f.model.Busy = false
	f.model.CleanupFailed = true
	f.model.Stage = importui.StageResult
	f.model.Result.Status = "failed"
	f.model.Error = s.importMessage("无法清理导入临时文件。临时文件可能仍留在本机。")
	if s.closing && s.historyImportQuitAborted != nil {
		s.historyImportQuitAborted()
	}
	s.closing = false
	s.invalidateImport()
}

func (s *desktopSession) showHistoryImportTargetCloseError(f *historyImportFlow) {
	if s.historyImport != f {
		return
	}
	// The target cannot be closed safely in this process. Do not restart the
	// ordinary runtime against it. Process exit releases its remaining handles.
	f.cancel = nil
	f.closing = false
	f.cleanupFailed = false
	f.model.Busy = false
	f.model.CleanupFailed = false
	f.model.ExitOnly = true
	f.model.Stage = importui.StageResult
	f.model.Result.Status = "failed"
	f.model.Error = s.importMessage("本机历史库无法安全关闭。请退出桌面端。")
	if s.closing && s.historyImportQuitAborted != nil {
		s.historyImportQuitAborted()
	}
	s.closing = false
	s.invalidateImport()
}

func (s *desktopSession) showHistoryImportCloseError(f *historyImportFlow, err error) {
	if errors.Is(err, historyimport.ErrTargetClose) {
		s.showHistoryImportTargetCloseError(f)
		return
	}
	s.showHistoryImportCleanupError(f)
}

func (s *desktopSession) openHistoryImport(pluginID string) {
	if s.closing || s.starting || s.runtime == nil || s.historyImport != nil {
		return
	}
	f := &historyImportFlow{
		model:    importui.Model{Stage: importui.StageSource, SelectedID: pluginID, Busy: true},
		progress: make(chan historyimport.Progress, 1),
	}
	s.historyImport = f
	s.invalidateImport()
	ctx, cancel := context.WithTimeout(s.ctx, 20*time.Second)
	f.cancel = cancel
	language := s.currentLanguage()
	s.workers.Go(func() {
		defer cancel()
		installed, err := s.g.c.Plugins(ctx)
		var catalog api.PluginMarketplace
		if err == nil {
			catalog, _ = s.g.c.PluginMarketplace(ctx, false)
		}
		sources := historyImportSources(installed, catalog, language)
		mygo.RunOnMain(func() {
			if s.historyImport != f {
				return
			}
			f.cancel = nil
			f.model.Busy = false
			if f.closing || s.closing {
				s.disposeHistoryImport()
				return
			}
			if err != nil {
				f.model.Error = s.importMessage("无法读取已安装插件。请重试。")
			} else {
				f.model.Sources = sources
				if f.model.SelectedID == "" && len(sources) == 1 && !sources[0].Disabled {
					f.model.SelectedID = sources[0].PluginID
				}
				if f.model.SelectedID != "" && !historyImportSourceAvailable(f.model.Sources, f.model.SelectedID) {
					f.model.Error = s.importMessage("插件未安装或此平台不可用。")
				}
				if len(sources) == 1 && f.model.SelectedID == sources[0].PluginID && !sources[0].Disabled {
					f.sourcePath = defaultMaccySourcePath()
					f.model.SourceLocation = f.sourcePath
				}
			}
			s.invalidateImport()
		})
	})
}

func historyImportSources(installed []api.PluginInfo, catalog api.PluginMarketplace, language string) []importui.Source {
	platforms := make(map[string][]string, len(catalog.Plugins))
	for _, entry := range catalog.Plugins {
		platforms[entry.ID] = entry.Platforms
	}
	var sources []importui.Source
	for _, info := range installed {
		if !slices.Contains(info.Capabilities, plugin.CapHistoryImporter) {
			continue
		}
		name, summary := info.Name, info.Summary
		if text, ok := settings.Pick(info.I18N, language); ok {
			if text.Name != "" {
				name = text.Name
			}
			if text.Summary != "" {
				summary = text.Summary
			}
		}
		if name == "" {
			name = info.ID
		}
		catalogID := info.ImplementationID
		if catalogID == "" {
			catalogID = info.ID
		}
		allowed := platforms[catalogID]
		sources = append(sources, importui.Source{
			PluginID: info.ID, Name: name, Summary: summary,
			Disabled: len(allowed) > 0 && !slices.Contains(allowed, runtime.GOOS),
		})
	}
	return sources
}

func historyImportSourceAvailable(sources []importui.Source, id string) bool {
	for _, source := range sources {
		if source.PluginID == id {
			return !source.Disabled
		}
	}
	return false
}

func defaultMaccySourcePath() string {
	if runtime.GOOS != "darwin" {
		return ""
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	path := filepath.Join(base, "Maccy", "Storage.sqlite")
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return ""
	}
	return path
}

func (s *desktopSession) viewHistoryImport(c *ui.Context) {
	f := s.historyImport
	if f == nil {
		return
	}
	if f.model.Stage == importui.StageProgress {
		select {
		case progress := <-f.progress:
			stopping := f.model.Progress.Phase == "stopping"
			f.model.Progress = importui.Progress{
				Phase: "import", Processed: importCount(progress.Processed), Total: importCount(progress.Total),
				Imported: importCount(progress.Imported), Skipped: importCount(progress.Skipped),
			}
			if stopping {
				f.model.Progress.Phase = "stopping"
			} else if progress.Verifying {
				f.model.Progress.Phase = "verify"
			}
		default:
		}
		if f.model.Busy {
			c.After(50 * time.Millisecond)
		}
	}
	f.model.Language = s.currentLanguage()
	f.model.WindowControls = s.windowControls
	f.model.LeadingControls = s.leadingWindowControls
	f.model.DecorateRoot = func(c *ui.Context, root ui.Element) {
		s.decorateRoot(c, root, 1, c.Theme().Dark)
	}
	actions := importui.Actions{
		SelectSource: s.selectHistoryImportSource,
		PickSource:   s.pickHistoryImportSource,
		Prepare:      s.prepareHistoryImport,
		Next:         s.nextHistoryImport,
		Back:         s.backHistoryImport,
		Start:        s.startHistoryImport,
		Cancel:       s.cancelHistoryImport,
		Close:        s.disposeHistoryImport,
	}
	if f.model.ExitOnly {
		actions.Close = func() { mygo.App.Quit() }
	} else if !f.cleanupFailed {
		actions.Retry = s.retryHistoryImport
	}
	importui.Render(c, &f.model, actions)
}

func importCount(n int64) int {
	if n <= 0 {
		return 0
	}
	maxInt := int(^uint(0) >> 1)
	if n > int64(maxInt) {
		return maxInt
	}
	return int(n)
}

func importPreviewModel(p historyimport.Preview, copyFiles bool) importui.Preview {
	return importui.Preview{
		Supported:   importCount(p.Ready + p.AlreadyImported),
		Unsupported: importCount(p.Unsupported + p.Changed + p.Oversized),
		Missing:     importCount(p.Missing), Files: importCount(p.Files),
		AgeRemoval: importCount(p.AgeRemoval), CountRemoval: importCount(p.CountRemoval),
		Bytes: p.Bytes, CapacityIncrease: p.CapacityIncrease, FilesKnown: copyFiles,
	}
}

func (s *desktopSession) selectHistoryImportSource(id string) {
	f := s.historyImport
	if f == nil || f.model.Busy || !historyImportSourceAvailable(f.model.Sources, id) {
		return
	}
	f.model.SelectedID = id
	f.model.Error = ""
	f.sourcePath = ""
	f.model.SourceLocation = ""
	if len(f.model.Sources) == 1 {
		f.sourcePath = defaultMaccySourcePath()
		f.model.SourceLocation = f.sourcePath
	}
	s.invalidateImport()
}

func (s *desktopSession) pickHistoryImportSource() {
	f := s.historyImport
	if f == nil || f.model.Busy || f.model.SelectedID == "" {
		return
	}
	selected, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Title: s.importMessage("选择源数据文件"), DefaultPath: f.sourcePath,
	})
	if err != nil {
		f.model.Error = s.importMessage("无法打开文件选择窗口。请重试。")
	} else if len(selected) == 1 {
		f.sourcePath = selected[0]
		f.model.SourceLocation = selected[0]
		f.model.Error = ""
	}
	s.invalidateImport()
}

func (s *desktopSession) prepareHistoryImport() {
	f := s.historyImport
	if f == nil || f.model.Busy || f.closing || f.sourcePath == "" || !historyImportSourceAvailable(f.model.Sources, f.model.SelectedID) {
		return
	}
	f.model.Busy = true
	f.model.Error = ""
	s.invalidateImport()
	ctx, cancel := context.WithCancel(s.ctx)
	f.cancel = cancel
	selection := historyimport.Selection{TargetDir: s.dir, PluginID: f.model.SelectedID, SourcePath: f.sourcePath}
	pausedAlready := f.paused
	s.workers.Go(func() {
		defer cancel()
		s.runPrepareHistoryImport(ctx, f, selection, pausedAlready)
	})
}

func (s *desktopSession) runPrepareHistoryImport(ctx context.Context, f *historyImportFlow, selection historyimport.Selection, paused bool) {
	var err error
	if !paused {
		// Pausing must complete even if the user cancels preparation. Otherwise
		// a late success could leave the tray stopped with no active import UI.
		err = desktopprocess.Call(s.ctx, s.dir, desktopprocess.Helper, "pause-history-import", nil, nil)
		paused = err == nil
	}
	if err == nil {
		err = ctx.Err()
	}
	var preview historyimport.Preview
	if err == nil {
		var session *historyimport.Session
		session, err = historyimport.Open(ctx, selection)
		if err == nil {
			f.setSession(session)
			preview, err = session.Preview(ctx, false)
		}
	}
	var cleanupErr error
	if err != nil {
		cleanupErr = f.closeSession()
	}
	mygo.RunOnMain(func() {
		s.finishPrepareHistoryImport(f, paused, preview, err, cleanupErr)
	})
}

func (s *desktopSession) finishPrepareHistoryImport(f *historyImportFlow, paused bool, preview historyimport.Preview, err, cleanupErr error) {
	if s.historyImport != f {
		return
	}
	f.cancel = nil
	f.paused = paused
	f.model.Busy = false
	if errors.Is(err, historyimport.ErrTargetClose) {
		s.showHistoryImportTargetCloseError(f)
		return
	}
	if cleanupErr != nil {
		s.showHistoryImportCloseError(f, cleanupErr)
		return
	}
	if f.closing || s.closing {
		s.disposeHistoryImport()
		return
	}
	if err != nil {
		if paused {
			f.model.Error = s.importMessage("无法读取源数据。请检查文件并重试。")
		} else {
			f.model.Error = s.importMessage("无法暂停后台服务。请关闭独立服务后重试。")
		}
	} else {
		f.preview = preview
		f.model.Preview = importPreviewModel(preview, false)
		f.model.Options = importui.Options{}
		f.model.Stage = importui.StagePreview
	}
	s.invalidateImport()
}

func (s *desktopSession) nextHistoryImport() {
	f := s.historyImport
	if f == nil || f.model.Busy || f.model.Stage != importui.StagePreview || f.getSession() == nil {
		return
	}
	f.model.Stage = importui.StageConfirm
	f.model.Error = ""
	s.invalidateImport()
}

func (s *desktopSession) backHistoryImport() {
	f := s.historyImport
	if f == nil || f.model.Busy {
		return
	}
	if f.model.Stage == importui.StageConfirm {
		f.model.Stage = importui.StagePreview
		f.model.Error = ""
		s.invalidateImport()
		return
	}
	if f.model.Stage != importui.StagePreview {
		return
	}
	f.model.Busy = true
	s.invalidateImport()
	s.workers.Go(func() {
		cleanupErr := f.closeSession()
		mygo.RunOnMain(func() {
			if s.historyImport != f {
				return
			}
			f.model.Busy = false
			if cleanupErr != nil {
				s.showHistoryImportCloseError(f, cleanupErr)
				return
			}
			if f.closing || s.closing {
				s.disposeHistoryImport()
				return
			}
			f.model.Stage = importui.StageSource
			f.model.Error = ""
			s.invalidateImport()
		})
	})
}

func (s *desktopSession) startHistoryImport(options importui.Options) {
	f := s.historyImport
	if f == nil || f.closing || f.model.Busy || f.model.Stage != importui.StageConfirm || f.getSession() == nil ||
		(options.Retention != historyimport.PolicyPreserve && options.Retention != historyimport.PolicyCurrent) {
		return
	}
	f.model.Busy = true
	f.model.Stage = importui.StageProgress
	f.model.Progress = importui.Progress{Phase: "snapshot"}
	f.model.Error = ""
	s.invalidateImport()
	ctx, cancel := context.WithCancel(s.ctx)
	f.cancel = cancel
	displayed := f.preview
	selection := historyimport.Selection{TargetDir: s.dir, PluginID: f.model.SelectedID, SourcePath: f.sourcePath}
	session := f.getSession()
	s.workers.Go(func() {
		defer cancel()
		s.runHistoryImport(ctx, f, session, selection, displayed, options)
	})
}

func (s *desktopSession) runHistoryImport(ctx context.Context, f *historyImportFlow, session *historyimport.Session,
	selection historyimport.Selection, displayed historyimport.Preview, options importui.Options,
) {
	preview, err := session.Preview(ctx, options.CopyFiles)
	if err == nil {
		err = ctx.Err()
	}
	if err == nil && preview != displayed {
		s.showHistoryImportNewPreview(f, preview, options.CopyFiles)
		return
	}
	var report historyimport.Report
	if err == nil {
		s.showHistoryImportProgressPhase(f)
		report, err = session.Import(ctx, options.Retention, options.CopyFiles, f.recordHistoryImportProgress)
		if errors.Is(err, historyimport.ErrPreviewChanged) {
			var handled bool
			handled, err = s.refreshChangedHistoryImport(ctx, f, selection, options.CopyFiles)
			if handled {
				return
			}
		}
	}
	cleanupErr := f.closeSession()
	mygo.RunOnMain(func() {
		s.finishHistoryImport(f, report, err, cleanupErr)
	})
}

func (s *desktopSession) showHistoryImportNewPreview(f *historyImportFlow, preview historyimport.Preview, copyFiles bool) {
	mygo.RunOnMain(func() {
		if s.historyImport != f {
			return
		}
		f.cancel = nil
		f.model.Busy = false
		f.preview = preview
		f.model.Preview = importPreviewModel(preview, copyFiles)
		f.model.Stage = importui.StageConfirm
		f.model.Error = s.importMessage("导入预览已变化。请重新检查并确认。")
		if f.closing || s.closing {
			s.disposeHistoryImport()
			return
		}
		s.invalidateImport()
	})
}

func (s *desktopSession) showHistoryImportProgressPhase(f *historyImportFlow) {
	mygo.RunOnMain(func() {
		if s.historyImport == f && !f.closing && f.model.Progress.Phase != "stopping" {
			f.model.Progress.Phase = "import"
			s.invalidateImport()
		}
	})
}

func (f *historyImportFlow) recordHistoryImportProgress(progress historyimport.Progress) {
	select {
	case f.progress <- progress:
	default:
		select {
		case <-f.progress:
		default:
		}
		select {
		case f.progress <- progress:
		default:
		}
	}
}

func (s *desktopSession) refreshChangedHistoryImport(ctx context.Context, f *historyImportFlow,
	selection historyimport.Selection, copyFiles bool,
) (bool, error) {
	if cleanupErr := f.closeSession(); cleanupErr != nil {
		mygo.RunOnMain(func() {
			s.showHistoryImportCloseError(f, cleanupErr)
		})
		return true, cleanupErr
	}
	fresh, err := historyimport.Open(ctx, selection)
	if err != nil {
		return false, err
	}
	f.setSession(fresh)
	preview, err := fresh.Preview(ctx, copyFiles)
	if err != nil {
		return false, err
	}
	s.showHistoryImportNewPreview(f, preview, copyFiles)
	return true, nil
}

func (s *desktopSession) finishHistoryImport(f *historyImportFlow, report historyimport.Report, err, cleanupErr error) {
	if s.historyImport != f {
		return
	}
	f.cancel = nil
	f.model.Busy = false
	f.model.Result = importResultModel(report, err)
	f.model.Stage = importui.StageResult
	if errors.Is(err, historyimport.ErrTargetClose) {
		s.showHistoryImportTargetCloseError(f)
		return
	}
	if cleanupErr != nil {
		s.showHistoryImportCloseError(f, cleanupErr)
		return
	}
	if err != nil && !errors.Is(err, context.Canceled) {
		f.model.Error = s.importMessage("导入未完成。可以重试。")
	}
	if f.closing || s.closing {
		s.disposeHistoryImport()
		return
	}
	s.invalidateImport()
}

func importResultModel(report historyimport.Report, err error) importui.Result {
	status := report.Status
	if status == "" {
		if errors.Is(err, context.Canceled) {
			status = "cancelled"
		} else if err != nil {
			status = "failed"
		}
	}
	skipped := report.AlreadyImported + report.Unsupported + report.Missing + report.Changed + report.Oversized + report.Failed
	return importui.Result{
		Status: status, Imported: importCount(report.Imported), Skipped: importCount(skipped),
		Verified: importCount(report.Verified), RemovedByPolicy: importCount(report.RemovedByPolicy),
	}
}

func (s *desktopSession) cancelHistoryImport() {
	f := s.historyImport
	if f == nil || !f.model.Busy {
		return
	}
	if f.model.Stage == importui.StageProgress {
		f.model.Progress.Phase = "stopping"
	} else {
		f.closing = true
	}
	if f.cancel != nil {
		f.cancel()
	}
	s.invalidateImport()
}

func (s *desktopSession) retryHistoryImport() {
	f := s.historyImport
	if f == nil || f.model.Busy || f.cleanupFailed || f.model.Stage != importui.StageResult {
		return
	}
	f.model.Stage = importui.StageSource
	f.model.Error = ""
	s.prepareHistoryImport()
}

// disposeHistoryImport waits for any worker before releasing the destination
// lock. The old Desktop screen is replaced only after Session.Close completes.
func (s *desktopSession) disposeHistoryImport() {
	f := s.historyImport
	if f == nil || f.closing && f.model.Busy {
		if f != nil {
			f.closing = true
			if f.cancel != nil {
				f.cancel()
			}
		}
		return
	}
	f.closing = true
	if !f.paused && f.getSession() == nil {
		s.historyImport = nil
		if s.closing {
			mygo.App.Quit()
		} else {
			s.invalidateImport()
		}
		return
	}
	f.model.Busy = true
	s.invalidateImport()
	s.workers.Go(func() {
		cleanupErr := f.closeSession()
		mygo.RunOnMain(func() {
			if s.historyImport != f {
				return
			}
			if cleanupErr != nil {
				s.showHistoryImportCloseError(f, cleanupErr)
				return
			}
			s.historyImport = nil
			if f.paused {
				if s.runtime != nil {
					s.runtime.screen.Close()
					s.runtime.cancel()
					s.runtime = nil
				}
				s.historyImportResuming = true
				s.startRuntime(startNormally)
				return
			}
			if s.closing {
				mygo.App.Quit()
				return
			}
			s.invalidateImport()
		})
	})
}
