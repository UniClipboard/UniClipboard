package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/uniclipboard/unic/internal/desktopupdate"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
	paths "github.com/uniclipboard/unic/internal/localpaths"
	"github.com/uniclipboard/unic/internal/servicelaunch"
	"github.com/uniclipboard/unic/internal/servicelifecycle"
)

var (
	desktopUpdateFeed         = desktopupdate.FeedBase
	desktopUpdateInitialDelay = 10 * time.Second
)

const (
	desktopUpdateInterval = 24 * time.Hour
	desktopUpdateRetry    = time.Hour
)

type desktopUpdatePreferences struct {
	AutomaticChecks    *bool     `json:"automaticChecks,omitempty"`
	AutomaticDownloads bool      `json:"automaticDownloads,omitempty"`
	SkippedVersion     string    `json:"skippedVersion,omitempty"`
	LastCheck          time.Time `json:"lastCheck,omitzero"`
}

type desktopUpdateSelection struct {
	api.DesktopUpdateSelection
	identity          api.DesktopUpdateRequest
	channel, language string
	version, address  string
	size              int64
	source            *desktopupdate.Source
}

func (s *desktopUpdateSelection) newer() bool {
	current, currentOK := desktopupdate.ParseNumberedVersion(s.identity.CurrentVersion)
	candidate, candidateOK := desktopupdate.ParseNumberedVersion(s.version)
	return currentOK && candidateOK && slices.Compare(current[:], candidate[:]) < 0
}

type desktopUpdateService struct {
	settings  *config.Manager
	lifecycle *servicelifecycle.Service
	dir       string
	socket    string
	work      chan struct{} // one feed request or signed archive transfer at a time
	wake      chan struct{}

	mu sync.Mutex
	// A periodic check cannot revoke the selection held by a manual check.
	manual, automatic, latest *desktopUpdateSelection
	identity                  api.DesktopUpdateRequest
	prefs                     desktopUpdatePreferences
	next                      time.Time
}

const deltaRoute = "GET /v1/desktop/update/delta/{token}"

func registerDesktopUpdate(ctx context.Context, mux *http.ServeMux, settings *config.Manager, lifecycle *servicelifecycle.Service, dir, sock string) {
	u := &desktopUpdateService{
		settings: settings, lifecycle: lifecycle, dir: dir, socket: sock,
		work: make(chan struct{}, 1), wake: make(chan struct{}, 1),
	}
	mux.HandleFunc("POST /v1/desktop/update/register", u.register)
	mux.HandleFunc("GET /v1/desktop/update/status", u.status)
	mux.HandleFunc("POST /v1/desktop/update/preferences", u.setPreferences)
	mux.HandleFunc("POST /v1/desktop/update/candidate", u.candidate)
	mux.HandleFunc("POST /v1/desktop/update/check", u.manualCheck)
	mux.HandleFunc("GET /v1/desktop/update/archive/{token}", u.archive)
	mux.HandleFunc(deltaRoute, u.archive)
	if lifecycle.Info().Mode == servicelifecycle.ModeCLITemporary {
		return
	}
	if raw, err := os.ReadFile(filepath.Join(dir, "updater.json")); err == nil {
		var prefs desktopUpdatePreferences
		if json.Unmarshal(raw, &prefs) == nil {
			u.prefs = prefs
		}
	}
	go u.schedule(ctx)
}

func (u *desktopUpdateService) available() bool {
	info := u.lifecycle.Info()
	return !info.Retiring && info.Mode != servicelifecycle.ModeCLITemporary && desktopUpdateAllowed()
}

func (u *desktopUpdateService) admit(w http.ResponseWriter) bool {
	if u.available() {
		return true
	}
	http.Error(w, "desktop updates are unavailable", http.StatusConflict)
	return false
}

func (u *desktopUpdateService) begin() bool {
	select {
	case u.work <- struct{}{}:
		return true
	default:
		return false
	}
}

func readDesktopUpdateRequest(w http.ResponseWriter, r *http.Request) (api.DesktopUpdateRequest, bool) {
	var req api.DesktopUpdateRequest
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req) != nil {
		http.Error(w, "invalid update request", http.StatusBadRequest)
		return api.DesktopUpdateRequest{}, false
	}
	key, err := base64.StdEncoding.DecodeString(req.PublicKey)
	if err != nil || len(key) != ed25519.PublicKeySize || req.CurrentVersion == "" || len(req.CurrentVersion) > 96 {
		http.Error(w, "invalid update identity", http.StatusBadRequest)
		return api.DesktopUpdateRequest{}, false
	}
	return req, true
}

func writeDesktopUpdateJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(value)
}

func (u *desktopUpdateService) register(w http.ResponseWriter, r *http.Request) {
	if !u.admit(w) {
		return
	}
	req, ok := readDesktopUpdateRequest(w, r)
	if !ok {
		return
	}
	if _, valid := desktopupdate.ParseNumberedVersion(req.CurrentVersion); !valid {
		http.Error(w, "invalid update identity", http.StatusBadRequest)
		return
	}
	u.mu.Lock()
	if u.identity != req {
		u.identity = req
		u.next = time.Now().Add(desktopUpdateInitialDelay)
		u.reschedule()
	}
	status := u.statusLocked()
	u.mu.Unlock()
	writeDesktopUpdateJSON(w, status)
}

func (u *desktopUpdateService) automaticChecksLocked() bool {
	return u.prefs.AutomaticChecks == nil || *u.prefs.AutomaticChecks
}

func (u *desktopUpdateService) matches(cur *desktopUpdateSelection, req api.DesktopUpdateRequest) bool {
	prefs := u.settings.Current().Desktop
	return cur != nil && cur.identity == req && cur.channel == prefs.UpdateChannel && cur.language == prefs.Language
}

func (u *desktopUpdateService) candidateLocked(req api.DesktopUpdateRequest) *desktopUpdateSelection {
	cur := u.latest
	if !u.matches(cur, req) || !cur.newer() || u.prefs.SkippedVersion == cur.version {
		return nil
	}
	return cur
}

func (u *desktopUpdateService) statusLocked() api.DesktopUpdateStatus {
	status := api.DesktopUpdateStatus{
		AutoCheckUpdate:    u.automaticChecksLocked(),
		AutoDownloadUpdate: u.prefs.AutomaticDownloads,
	}
	if cur := u.candidateLocked(u.identity); cur != nil {
		status.AvailableVersion = cur.version
	}
	return status
}

func (u *desktopUpdateService) status(w http.ResponseWriter, _ *http.Request) {
	if !u.admit(w) {
		return
	}
	u.mu.Lock()
	status := u.statusLocked()
	u.mu.Unlock()
	writeDesktopUpdateJSON(w, status)
}

func (u *desktopUpdateService) setPreferences(w http.ResponseWriter, r *http.Request) {
	if !u.admit(w) {
		return
	}
	var req api.DesktopUpdatePreferences
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req) != nil {
		http.Error(w, "invalid update preferences", http.StatusBadRequest)
		return
	}
	if _, valid := desktopupdate.ParseNumberedVersion(req.SkipVersion); req.SkipVersion != "" && !valid {
		http.Error(w, "invalid skipped version", http.StatusBadRequest)
		return
	}
	u.mu.Lock()
	prefs := u.prefs
	if req.AutoCheckUpdate != nil {
		prefs.AutomaticChecks = req.AutoCheckUpdate
	}
	if req.AutoDownloadUpdate != nil {
		prefs.AutomaticDownloads = *req.AutoDownloadUpdate
	}
	if req.SkipVersion != "" {
		prefs.SkippedVersion = req.SkipVersion
	}
	if err := u.savePreferences(prefs); err != nil {
		u.mu.Unlock()
		http.Error(w, "cannot save update preferences", http.StatusInternalServerError)
		return
	}
	wasAutomatic := u.automaticChecksLocked()
	u.prefs = prefs
	if !wasAutomatic && u.automaticChecksLocked() {
		u.next = time.Now().Add(desktopUpdateInitialDelay)
	}
	u.reschedule()
	status := u.statusLocked()
	u.mu.Unlock()
	writeDesktopUpdateJSON(w, status)
}

func (u *desktopUpdateService) savePreferences(prefs desktopUpdatePreferences) error {
	file, err := os.CreateTemp(u.dir, ".unic-update-prefs-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(file.Name()) }()
	err = json.NewEncoder(file).Encode(prefs)
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(file.Name(), filepath.Join(u.dir, "updater.json"))
}

func (u *desktopUpdateService) candidate(w http.ResponseWriter, r *http.Request) {
	if !u.admit(w) {
		return
	}
	req, ok := readDesktopUpdateRequest(w, r)
	if !ok {
		return
	}
	var reply api.DesktopUpdateSelection
	u.mu.Lock()
	if cur := u.candidateLocked(req); cur != nil && req == u.identity {
		reply = cur.DesktopUpdateSelection
	}
	u.mu.Unlock()
	writeDesktopUpdateJSON(w, reply)
}

func (u *desktopUpdateService) check(ctx context.Context, req api.DesktopUpdateRequest) (*desktopUpdateSelection, error) {
	prefs := u.settings.Current().Desktop
	source := &desktopupdate.Source{
		DownloadProxy: func() (string, error) { return u.settings.Current().Desktop.DownloadProxy, nil },
		Base:          desktopUpdateFeed, Target: runtime.GOOS + "-" + runtime.GOARCH,
		Key: req.PublicKey, CurrentVersion: req.CurrentVersion,
		Channel: func() string { return prefs.UpdateChannel }, Language: func() string { return prefs.Language },
	}
	body, err := source.Manifest(ctx, false)
	if err != nil {
		return nil, err
	}
	defer func() { _ = body.Close() }()
	manifest, err := io.ReadAll(body)
	var artifact struct {
		Version string `json:"version"`
		URL     string `json:"url"`
		Size    int64  `json:"size"`
	}
	if err != nil || json.Unmarshal(manifest, &artifact) != nil {
		return nil, errors.New("invalid desktop update manifest")
	}
	return &desktopUpdateSelection{
		DesktopUpdateSelection: api.DesktopUpdateSelection{Token: rand.Text(), Manifest: manifest},
		identity:               req, channel: prefs.UpdateChannel, language: prefs.Language,
		version: artifact.Version, address: artifact.URL, size: artifact.Size, source: source,
	}, nil
}

func (u *desktopUpdateService) checkedLocked(candidate *desktopUpdateSelection) {
	u.latest = candidate
	u.prefs.LastCheck = time.Now()
	_ = u.savePreferences(u.prefs)
	u.next = u.prefs.LastCheck.Add(desktopUpdateInterval)
	u.reschedule()
}

func (u *desktopUpdateService) manualCheck(w http.ResponseWriter, r *http.Request) {
	if !u.admit(w) {
		return
	}
	req, ok := readDesktopUpdateRequest(w, r)
	if !ok {
		return
	}
	// A manual check follows an explicit preference change without waiting for
	// the configuration watcher to observe the file write.
	_ = u.settings.Reload()
	u.mu.Lock()
	previous, registered, started := u.latest, u.identity == req, u.begin()
	u.mu.Unlock()
	if !started {
		if !registered {
			http.Error(w, "desktop update is busy", http.StatusConflict)
			return
		}
		select {
		case u.work <- struct{}{}:
		case <-r.Context().Done():
			return
		}
	}
	defer func() { <-u.work }()
	if !u.admit(w) {
		return
	}
	if !started {
		// A matching feed response published while the caller waited is fresh
		// for this request. Keep its archive available to the manual caller.
		u.mu.Lock()
		cur := u.latest
		if cur != previous && u.matches(cur, req) {
			u.manual = cur
			u.mu.Unlock()
			writeDesktopUpdateJSON(w, cur.DesktopUpdateSelection)
			return
		}
		u.mu.Unlock()
	}
	current, err := u.check(r.Context(), req)
	u.mu.Lock()
	if err == nil {
		u.manual = current
		if u.identity == req {
			u.checkedLocked(current)
		}
	} else if u.identity == req && r.Context().Err() == nil {
		u.latest = nil
		u.next = time.Now().Add(desktopUpdateRetry)
		u.reschedule()
	}
	u.mu.Unlock()
	if err != nil {
		http.Error(w, "desktop update check failed", http.StatusBadGateway)
		return
	}
	writeDesktopUpdateJSON(w, current.DesktopUpdateSelection)
}

func (u *desktopUpdateService) reschedule() {
	select {
	case u.wake <- struct{}{}:
	default:
	}
}

func (u *desktopUpdateService) schedule(ctx context.Context) {
	for ctx.Err() == nil {
		var timer *time.Timer
		var tick <-chan time.Time
		u.mu.Lock()
		if u.identity != (api.DesktopUpdateRequest{}) && u.automaticChecksLocked() {
			timer = time.NewTimer(time.Until(u.next))
			tick = timer.C
		}
		u.mu.Unlock()
		select {
		case <-ctx.Done():
		case <-u.wake:
		case <-tick:
			u.automaticCheck(ctx)
		}
		if timer != nil {
			timer.Stop()
		}
	}
}

func (u *desktopUpdateService) automaticCheck(ctx context.Context) {
	u.mu.Lock()
	req := u.identity
	if !u.automaticChecksLocked() || time.Now().Before(u.next) {
		u.mu.Unlock()
		return
	}
	if !u.available() {
		u.next = time.Now().Add(desktopUpdateRetry)
		u.mu.Unlock()
		return
	}
	if !u.begin() {
		u.next = time.Now().Add(desktopUpdateInitialDelay)
		u.mu.Unlock()
		return
	}
	u.mu.Unlock()
	current, err := u.check(ctx, req)

	u.mu.Lock()
	defer func() { <-u.work }()
	if u.identity != req || !u.automaticChecksLocked() || ctx.Err() != nil {
		u.mu.Unlock()
		return
	}
	if err != nil {
		u.latest = nil
		u.next = time.Now().Add(desktopUpdateRetry)
		u.mu.Unlock()
		return
	}
	u.automatic = current
	u.checkedLocked(current)
	present := u.candidateLocked(req) == current
	u.mu.Unlock()
	if present && u.available() && desktopUpdateCanPresent() {
		u.present()
	}
}

func desktopUpdateProgram() (string, error) {
	service, err := os.Executable()
	if err != nil {
		return "", err
	}
	service, err = paths.EvalSymlinks(service)
	if err != nil {
		return "", err
	}
	name := "unic-desktop"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	// Resolve the executable relative to unicd, never from IPC input or PATH.
	program := filepath.Join(filepath.Dir(service), name)
	info, err := os.Lstat(program)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || runtime.GOOS != "windows" && info.Mode().Perm()&0o111 == 0 {
		return "", errors.New("invalid desktop program")
	}
	return program, nil
}

func (u *desktopUpdateService) present() {
	program, err := desktopUpdateProgram()
	if err != nil {
		return
	}
	cmd := exec.Command(program, "--role", "update", "--background")
	if runtime.GOOS == "darwin" {
		// Restart confirmation can stop unicd. Keep launchd's process-group
		// termination signal away from the updater and its bundle swap helper.
		servicelaunch.ConfigureProcess(cmd)
	}
	cmd.Env = append(os.Environ(), "UNIC_HOME="+u.dir, "UNIC_SOCK="+u.socket)
	if os.Getenv("UNIC_DESKTOP_PROFILE_KIND") == "" {
		name, customHome := paths.ActiveProfile()
		kind := "default"
		if customHome || name != paths.DefaultProfileName {
			kind = "custom"
		}
		cmd.Env = append(cmd.Env, "UNIC_DESKTOP_PROFILE_KIND="+kind)
	}
	if cmd.Start() == nil {
		go func() { _ = cmd.Wait() }()
	}
}

func (u *desktopUpdateService) archive(w http.ResponseWriter, r *http.Request) {
	if !u.admit(w) {
		return
	}
	if !u.begin() {
		http.Error(w, "desktop update is busy", http.StatusConflict)
		return
	}
	defer func() { <-u.work }()
	token := r.PathValue("token")
	u.mu.Lock()
	current := u.manual
	if current == nil || current.Token != token {
		current = u.automatic
	}
	u.mu.Unlock()
	if current == nil || current.Token != token {
		http.Error(w, "desktop update selection expired", http.StatusNotFound)
		return
	}
	var archive io.ReadCloser
	var err error
	ctx := r.Context()
	if r.Header.Get(api.UpdateProgressHeader) == "bytes" {
		ctx = desktopupdate.WithProgress(ctx, func(n, _ int64) { api.WriteUpdateProgress(w, n) })
	}
	delta := r.Pattern == deltaRoute
	if delta {
		archive, err = current.source.OpenDelta(ctx)
	} else {
		archive, err = current.source.Open(ctx, current.address)
	}
	if errors.Is(err, desktopupdate.ErrNoDelta) {
		http.Error(w, "desktop delta unavailable", http.StatusNotFound)
		return
	}
	if err != nil {
		http.Error(w, "desktop update verification failed", http.StatusBadGateway)
		return
	}
	defer func() { _ = archive.Close() }()
	if delta {
		w.Header().Set("Content-Type", "application/octet-stream")
	} else {
		w.Header().Set("Content-Type", "application/gzip")
		w.Header().Set("Content-Length", strconv.FormatInt(current.size, 10))
	}
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(2 * time.Minute))
	_, _ = io.Copy(w, archive)
}
