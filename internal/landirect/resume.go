package landirect

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	partPrefix   = ".unic-lan-"
	partSuffix   = ".unicpart"
	stageMarker  = ".owner"
	stageData    = "data"
	diskReserve  = 1 << 30
	resumeExpiry = 7 * 24 * time.Hour
)

var receiveLocks sync.Map

type fileCheckpoint struct {
	Size       int64            `json:"size"`
	MtimeNS    int64            `json:"mtime_ns"`
	Blocks     map[int64]string `json:"chunks"`
	TransferID string           `json:"verified_transfer_id"`
}

type resumeState struct {
	Key      string                    `json:"key"`
	ID       string                    `json:"transfer_id"`
	Dir      string                    `json:"directory"`
	PeerID   string                    `json:"peer_id"`
	Stage    string                    `json:"temporary_directory"`
	Expires  time.Time                 `json:"expires_at"`
	Files    map[string]fileCheckpoint `json:"completed_chunks"`
	Total    int64                     `json:"total_bytes"`
	Verified int64                     `json:"verified_bytes"`
}

type receiverStage struct {
	directory *os.Root
	tree      *os.Root
	inbox     *os.Root
	state     resumeState
	stateDir  string
}

func destinationLock(dir string) (func(), bool) {
	name := filepath.Clean(dir)
	if _, exists := receiveLocks.LoadOrStore(name, true); exists {
		return nil, false
	}
	return func() { receiveLocks.Delete(name) }, true
}

func validStage(name string) bool {
	id, ok := strings.CutPrefix(name, partPrefix)
	if !ok {
		return false
	}
	id, ok = strings.CutSuffix(id, partSuffix)
	return ok && validTransferID(id)
}

func checkSpace(root *os.Root, bytes int64) error {
	free, err := freeBytes(root)
	if err != nil {
		return err
	}
	if bytes < 0 || free < uint64(bytes)+diskReserve {
		return ErrDiskFull
	}
	return nil
}

func validateDestination(dest Destination) error {
	if dest.PeerID == "" || !filepath.IsAbs(dest.Dir) || !filepath.IsAbs(dest.StateDir) || dest.TotalBytes < 0 || dest.FileCount < 0 ||
		dest.EntryCount < 0 || (dest.EntryCount != 0 && dest.EntryCount < dest.FileCount) {
		return ErrInvalidPayload
	}
	return nil
}

func openDestination(dest Destination) (*os.Root, error) {
	root, err := os.OpenRoot(dest.Dir)
	if err != nil {
		return nil, ErrUnavailable
	}
	if dest.Identity != nil {
		info, err := root.Stat(".")
		if err != nil || !os.SameFile(dest.Identity, info) {
			_ = root.Close()
			return nil, ErrUnavailable
		}
	}
	return root, nil
}

// CheckDestination checks the offered batch against free space. A retained
// checkpoint can reduce the requirement. Pull validates its exact listing.
func CheckDestination(dest Destination) error {
	if err := validateDestination(dest); err != nil {
		return err
	}
	root, err := openDestination(dest)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	bytes := dest.TotalBytes
	for _, state := range readResumeStates(dest.StateDir) {
		if state.Dir != filepath.Clean(dest.Dir) || state.PeerID != dest.PeerID ||
			state.Expires.Before(time.Now()) {
			continue
		}
		stage, err := openOwnedStage(root, state.Stage)
		if err == nil {
			_ = stage.Close()
			bytes = min(bytes, max(0, dest.TotalBytes-state.Verified))
		}
	}
	return checkSpace(root, bytes)
}

// ManifestKey binds a checkpoint to the ordered manifest and its owner.
func ManifestKey(owner string, entries []Entry) (string, error) {
	hash := sha256.New()
	enc := json.NewEncoder(hash)
	if err := enc.Encode(owner); err != nil {
		return "", ErrUnavailable
	}
	for _, entry := range entries {
		entry.ID = 0 // IDs are local to the new sender session.
		if err := enc.Encode(entry); err != nil {
			return "", ErrUnavailable
		}
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func readResumeStates(stateDir string) []resumeState {
	children, err := os.ReadDir(stateDir)
	if err != nil {
		return nil
	}
	var states []resumeState
	for _, child := range children {
		id, ok := strings.CutSuffix(child.Name(), ".json")
		if !ok || !validTransferID(id) || !child.Type().IsRegular() {
			continue
		}
		data, err := os.ReadFile(filepath.Join(stateDir, child.Name()))
		if err != nil {
			continue
		}
		var state resumeState
		if err := json.Unmarshal(data, &state); err == nil && validState(state, id) {
			states = append(states, state)
		}
	}
	return states
}

func validState(state resumeState, id string) bool {
	return state.ID == id && validStage(state.Stage) && filepath.IsAbs(state.Dir) &&
		state.Total >= 0 && state.Verified >= 0 && state.Verified <= state.Total &&
		state.Key != "" && state.PeerID != "" && state.Files != nil
}

func openOwnedStage(inbox *os.Root, name string) (*os.Root, error) {
	if !validStage(name) {
		return nil, ErrInvalidPayload
	}
	info, err := inbox.Lstat(name)
	if err != nil || !info.IsDir() {
		return nil, ErrUnavailable
	}
	stage, err := inbox.OpenRoot(name)
	if err != nil {
		return nil, ErrUnavailable
	}
	opened, err := stage.Stat(".")
	if err != nil || !os.SameFile(opened, info) {
		_ = stage.Close()
		return nil, ErrUnavailable
	}
	if !hasStageMarker(stage, name) {
		_ = stage.Close()
		return nil, ErrUnavailable
	}
	return stage, nil
}

func hasStageMarker(stage *os.Root, name string) bool {
	file, err := stage.Open(stageMarker)
	if err != nil {
		return false
	}
	defer func() { _ = file.Close() }()
	marker, err := io.ReadAll(io.LimitReader(file, int64(len(name)+1)))
	return err == nil && string(marker) == name
}

func createOwnedStage(inbox *os.Root) (string, *os.Root, error) {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", nil, ErrUnavailable
	}
	name := partPrefix + hex.EncodeToString(id[:]) + partSuffix
	if err := inbox.Mkdir(name, 0o700); err != nil {
		return "", nil, diskWriteError(err)
	}
	stage, err := inbox.OpenRoot(name)
	if err != nil {
		return "", nil, ErrUnavailable
	}
	if err = stage.WriteFile(stageMarker, []byte(name), 0o600); err == nil {
		err = stage.Mkdir(stageData, 0o700)
	}
	if err != nil {
		_ = stage.Close()
		_ = inbox.RemoveAll(name)
		return "", nil, diskWriteError(err)
	}
	return name, stage, nil
}

func chooseResume(inbox *os.Root, dest Destination, key string) (resumeState, *os.Root) {
	var chosen resumeState
	var stage *os.Root
	for _, state := range readResumeStates(dest.StateDir) {
		if state.Key != key || state.Dir != filepath.Clean(dest.Dir) || state.PeerID != dest.PeerID ||
			state.Expires.Before(time.Now()) || (stage != nil && state.Verified <= chosen.Verified) {
			continue
		}
		candidate, err := openOwnedStage(inbox, state.Stage)
		if err == nil {
			if stage != nil {
				_ = stage.Close()
			}
			stage, chosen = candidate, state
		}
	}
	return chosen, stage
}

func openReceiverStage(inbox *os.Root, dest Destination, transferID, key string) (*receiverStage, error) {
	if err := os.MkdirAll(dest.StateDir, 0o700); err != nil {
		return nil, diskWriteError(err)
	}
	for _, state := range readResumeStates(dest.StateDir) {
		if state.ID == transferID && (state.Key != key || state.Dir != filepath.Clean(dest.Dir)) {
			return nil, ErrInvalidPayload
		}
	}
	state, stage := chooseResume(inbox, dest, key)
	created := stage == nil
	if created {
		name, opened, err := createOwnedStage(inbox)
		if err != nil {
			return nil, err
		}
		stage = opened
		state = resumeState{Key: key, Dir: filepath.Clean(dest.Dir), PeerID: dest.PeerID, Total: dest.TotalBytes,
			Stage: name, Files: make(map[string]fileCheckpoint)}
	}
	previous := state.ID
	state.ID = transferID
	tree, err := stage.OpenRoot(stageData)
	if err != nil {
		_ = stage.Close()
		if created {
			_ = removeOwnedStage(inbox, state.Stage)
		}
		return nil, ErrUnavailable
	}
	r := &receiverStage{inbox: inbox, directory: stage, tree: tree, state: state, stateDir: dest.StateDir}
	if err := r.save(); err != nil {
		r.close()
		if created {
			_ = removeOwnedStage(inbox, state.Stage)
		}
		return nil, err
	}
	if previous != "" && previous != transferID {
		_ = os.Remove(filepath.Join(dest.StateDir, previous+".json"))
	}
	return r, nil
}

func (r *receiverStage) close() {
	_ = r.tree.Close()
	_ = r.directory.Close()
}

func (r *receiverStage) save() error {
	r.state.Expires = time.Now().Add(resumeExpiry)
	return writeResumeState(r.stateDir, r.state)
}

func writeResumeState(dir string, state resumeState) error {
	file, err := os.CreateTemp(dir, ".checkpoint-*")
	if err != nil {
		return diskWriteError(err)
	}
	defer func() { _ = os.Remove(file.Name()) }()
	err = json.NewEncoder(file).Encode(state)
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(file.Name(), filepath.Join(dir, state.ID+".json"))
	}
	if err != nil {
		return diskWriteError(err)
	}
	return nil
}

// takePriorFiles adopts independently matching files from other interrupted
// manifests. The move gives the new stage exclusive ownership of the bytes.
func (r *receiverStage) takePriorFiles(entries []Entry) error {
	var candidates []Entry
	for _, entry := range entries {
		if !entry.Directory && len(r.state.Files[entry.Path].Blocks) == 0 {
			candidates = append(candidates, entry)
		}
	}
	for _, previous := range readResumeStates(r.stateDir) {
		if previous.ID == r.state.ID || previous.Stage == r.state.Stage || previous.Dir != r.state.Dir ||
			previous.PeerID != r.state.PeerID || previous.Expires.Before(time.Now()) || len(candidates) == 0 {
			continue
		}
		var err error
		candidates, err = r.takeFiles(previous, candidates)
		if err != nil {
			return err
		}
	}
	return nil
}

func (r *receiverStage) takeFiles(previous resumeState, candidates []Entry) ([]Entry, error) {
	stage, err := openOwnedStage(r.inbox, previous.Stage)
	if err != nil {
		return candidates, nil
	}
	defer func() { _ = stage.Close() }()
	tree, err := stage.OpenRoot(stageData)
	if err != nil {
		return candidates, nil
	}
	defer func() { _ = tree.Close() }()
	remaining := candidates[:0]
	for _, entry := range candidates {
		checkpoint, ok := previous.Files[entry.Path]
		if !ok || !r.takeFile(tree, entry, checkpoint) {
			remaining = append(remaining, entry)
			continue
		}
		r.state.Files[entry.Path] = checkpoint
		delete(previous.Files, entry.Path)
		for i := range checkpoint.Blocks {
			if i >= 0 && i < chunkCount(entry.Size) {
				_, n := chunkBounds(entry.Size, i)
				previous.Verified = max(0, previous.Verified-n)
			}
		}
	}
	if len(remaining) < len(candidates) {
		if err := r.save(); err != nil {
			return nil, err
		}
		if err := writeResumeState(r.stateDir, previous); err != nil {
			return nil, err
		}
	}
	return remaining, nil
}

func (r *receiverStage) takeFile(tree *os.Root, entry Entry, checkpoint fileCheckpoint) bool {
	if len(checkpoint.Blocks) == 0 || entry.Size != checkpoint.Size || entry.MtimeNS != checkpoint.MtimeNS {
		return false
	}
	name := filepath.FromSlash(entry.Path)
	stat, err := tree.Lstat(name)
	if err != nil || !stat.Mode().IsRegular() {
		return false
	}
	return renameNoReplace(tree, name, r.tree, name) == nil
}

func (r *receiverStage) finish() {
	if err := removeOwnedStage(r.inbox, r.state.Stage); err == nil {
		_ = os.Remove(filepath.Join(r.stateDir, r.state.ID+".json"))
	}
}

func removeOwnedStage(inbox *os.Root, name string) error {
	root, err := openOwnedStage(inbox, name)
	if err != nil {
		return err
	}
	_ = root.Close()
	if err := inbox.RemoveAll(name); err != nil {
		return ErrUnavailable
	}
	return nil
}

// Sweep removes only journal-owned, expired staging directories.
func Sweep(stateDir string) error {
	var failures error
	now := time.Now()
	for _, state := range readResumeStates(stateDir) {
		if !state.Expires.Before(now) {
			continue
		}
		unlock, locked := destinationLock(state.Dir)
		if !locked {
			continue
		}
		failures = errors.Join(failures, sweepState(stateDir, state))
		unlock()
	}
	return failures
}

func sweepState(stateDir string, state resumeState) error {
	stateFile := filepath.Join(stateDir, state.ID+".json")
	data, err := os.ReadFile(stateFile)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return ErrUnavailable
	}
	var current resumeState
	if json.Unmarshal(data, &current) != nil || current.Stage != state.Stage || current.Expires.After(time.Now()) {
		return nil
	}
	inbox, err := os.OpenRoot(state.Dir)
	if err != nil {
		return ErrUnavailable
	}
	defer func() { _ = inbox.Close() }()
	// A completed transfer may already have removed its staging tree.
	if _, err := inbox.Lstat(state.Stage); !errors.Is(err, os.ErrNotExist) {
		if err := removeOwnedStage(inbox, state.Stage); err != nil {
			return err
		}
	}
	err = os.Remove(stateFile)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return ErrUnavailable
	}
	return nil
}

func checkEmpty(r io.Reader) error {
	if _, err := io.ReadFull(r, make([]byte, 1)); !errors.Is(err, io.EOF) {
		return ErrInvalidPayload
	}
	return nil
}
