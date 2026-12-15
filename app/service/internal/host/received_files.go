package host

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	engineapi "github.com/uniclipboard/unic/engine/api"
	dirapi "github.com/uniclipboard/unic/engine/api/directory"
	"github.com/uniclipboard/unic/internal/localcontent"
	paths "github.com/uniclipboard/unic/internal/localpaths"
)

const receivedFilePrefix = "desktop-received:"

var errDownloadsUnavailable = errors.New("system download directory is unavailable")

type receiveDestination struct {
	path      string
	file      func(context.Context, engineapi.ReceivedFile) (engineapi.PersistentFileSource, error)
	directory func(context.Context, engineapi.ReceivedDirectory) (engineapi.StoredDirectory, error)
	lan       func() (engineapi.LANDirectDestination, error)
}

func configureReceiveDestination(inbox, dataDir string) (receiveDestination, error) {
	if inbox != "" {
		return receiveDestinationAt(inbox, dataDir)
	}
	downloads, legacy := downloadsFixture()
	if legacy {
		return receiveDestination{}, nil
	}
	var resolveErr error
	if downloads == "" {
		downloads, resolveErr = systemDownloadsDir()
	}
	var path string
	if resolveErr == nil && filepath.IsAbs(downloads) {
		path = filepath.Clean(downloads)
	}
	// Open the default directory on first use so an unavailable Downloads
	// folder does not prevent text sync or a config edit.
	var mu sync.Mutex
	var active receiveDestination
	open := func() (receiveDestination, error) {
		mu.Lock()
		defer mu.Unlock()
		if active.file != nil {
			return active, nil
		}
		if path == "" {
			return receiveDestination{}, errDownloadsUnavailable
		}
		resolved, err := paths.EvalSymlinks(path)
		if err != nil {
			return receiveDestination{}, errDownloadsUnavailable
		}
		dest, err := receiveDestinationAt(resolved, dataDir)
		if err == nil {
			active = dest
		}
		return dest, err
	}
	return receiveDestination{
		path: path,
		file: func(ctx context.Context, file engineapi.ReceivedFile) (engineapi.PersistentFileSource, error) {
			dest, err := open()
			if err != nil {
				return nil, err
			}
			return dest.file(ctx, file)
		},
		directory: func(ctx context.Context, directory engineapi.ReceivedDirectory) (engineapi.StoredDirectory, error) {
			dest, err := open()
			if err != nil {
				return engineapi.StoredDirectory{}, err
			}
			return dest.directory(ctx, directory)
		},
		lan: func() (engineapi.LANDirectDestination, error) {
			dest, err := open()
			if err != nil {
				return engineapi.LANDirectDestination{}, err
			}
			return dest.lan()
		},
	}, nil
}

func receiveDestinationAt(inbox, dataDir string) (receiveDestination, error) {
	file, err := receivedFileWriter(inbox, dataDir)
	if err != nil {
		return receiveDestination{}, err
	}
	return receiveDestination{
		path: inbox, file: file, directory: receivedDirectoryWriter(inbox, dataDir),
		lan: func() (engineapi.LANDirectDestination, error) { return lanDestination(inbox, dataDir) },
	}, nil
}

func lanDestination(inbox, dataDir string) (engineapi.LANDirectDestination, error) {
	dir, err := paths.EvalSymlinks(inbox)
	if err != nil {
		return engineapi.LANDirectDestination{}, errDownloadsUnavailable
	}
	err = paths.CheckReceiveDirectory(dir, dataDir)
	if err != nil {
		return engineapi.LANDirectDestination{}, err
	}
	identity, err := os.Stat(dir)
	if err != nil || !identity.IsDir() {
		return engineapi.LANDirectDestination{}, errDownloadsUnavailable
	}
	return engineapi.LANDirectDestination{Directory: dir, Identity: identity, Adopt: func(path string, directory bool) (engineapi.PersistentFileSource, error) {
		current, statErr := os.Stat(dir)
		if statErr != nil || !os.SameFile(identity, current) || filepath.Dir(path) != dir {
			return nil, errDownloadsUnavailable
		}
		info, err := os.Lstat(path)
		if err != nil {
			return nil, errDownloadsUnavailable
		}
		if directory && info.IsDir() {
			return localcontent.NewDirectorySource(path, info), nil
		}
		if !directory && info.Mode().IsRegular() {
			return receivedPathSource{pathSource{Path: path}}, nil
		}
		return nil, errDownloadsUnavailable
	}}, nil
}

// receivedPathSource belongs to the desktop host. Engine stores its reference
// unchanged and never interprets the encoded path or receives deletion rights.
type receivedPathSource struct{ pathSource }

func (s receivedPathSource) PersistentRef() string {
	return receivedFilePrefix + base64.RawURLEncoding.EncodeToString([]byte(s.Path))
}

// desktopFilePath interprets both local-copy references and custom receive references.
func desktopFilePath(ref string) (string, error) {
	if value, ok := strings.CutPrefix(ref, receivedFilePrefix); ok {
		decoded, err := base64.RawURLEncoding.DecodeString(value)
		if err != nil {
			return "", errors.New("invalid desktop file reference")
		}
		ref = string(decoded)
	}
	if !filepath.IsAbs(ref) {
		return "", errors.New("invalid desktop file reference")
	}
	return ref, nil
}
func resolveDesktopFile(ref string) engineapi.FileSource {
	if localcontent.IsDirectoryRef(ref) {
		return localcontent.ResolveDirectory(ref)
	}
	path, err := desktopFilePath(ref)
	if err != nil {
		return nil
	}
	if strings.HasPrefix(ref, receivedFilePrefix) {
		return receivedPathSource{pathSource{Path: path}}
	}
	return pathSource{Path: path}
}

// receivedFileWriter captures the active startup destination. Configuration
// changes require restart. Only this host interprets the selected directory.
func receivedFileWriter(directory, dataDir string) (func(context.Context, engineapi.ReceivedFile) (engineapi.PersistentFileSource, error), error) {
	if directory == "" {
		return nil, nil
	}
	resolved, identity, err := paths.ResolveReceiveDirectory(directory, dataDir)
	if err != nil {
		return nil, err
	}
	return func(ctx context.Context, file engineapi.ReceivedFile) (engineapi.PersistentFileSource, error) {
		current, err := os.Stat(resolved)
		if err != nil || !os.SameFile(identity, current) {
			return nil, errors.New("custom receive directory changed")
		}
		root, err := os.OpenRoot(resolved)
		if err != nil {
			return nil, err
		}
		defer func() { _ = root.Close() }()
		if file.Name == "" || file.Name == "." || file.Name == ".." || strings.ContainsAny(file.Name, "/\\\x00") {
			return nil, errors.New("invalid received filename")
		}
		name := file.Name
		if !filepath.IsLocal(name) {
			// Keep receiving Windows device names that were previously made safe by the prefix.
			name = "_" + name
			if !filepath.IsLocal(name) {
				return nil, errors.New("invalid received filename")
			}
		}
		out, relative, err := openReceivedFile(root, name)
		if err != nil {
			return nil, errors.New("custom received file could not be opened")
		}
		_, err = io.CopyN(out, contextFileReader{ctx, file.Reader}, file.Size)
		if err == nil {
			err = out.Sync()
		}
		if cerr := out.Close(); err == nil {
			err = cerr
		}
		// Even partial destinations remain user-managed; never remove them here.
		if err != nil {
			return nil, errors.New("custom received file could not be saved")
		}
		return receivedPathSource{pathSource{Path: filepath.Join(resolved, relative)}}, nil
	}, nil
}

// The system clipboard carries the file path, so the file manager pastes its basename.
// Isolate a collision in a new parent directory while preserving that basename.
func openReceivedFile(root *os.Root, name string) (*os.File, string, error) {
	const flags = os.O_CREATE | os.O_EXCL | os.O_WRONLY
	out, err := root.OpenFile(name, flags, 0o600)
	if !errors.Is(err, os.ErrExist) {
		return out, name, err
	}
	dir := "unic-received-" + randomID()
	if err := root.Mkdir(dir, 0o700); err != nil {
		return nil, "", err
	}
	relative := filepath.Join(dir, name)
	out, err = root.OpenFile(relative, flags, 0o600)
	if err != nil {
		_ = root.Remove(dir)
	}
	return out, relative, err
}

type contextFileReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r contextFileReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}

// receivedDirectoryWriter publishes a complete tree into one exclusive batch.
// The ordinary writer has already validated this destination outside DataDir.
func receivedDirectoryWriter(directory, dataDir string) func(context.Context, engineapi.ReceivedDirectory) (engineapi.StoredDirectory, error) {
	if directory == "" {
		return nil
	}
	resolved, resolveErr := paths.EvalSymlinks(directory)
	identity, statErr := os.Stat(resolved)
	return func(ctx context.Context, in engineapi.ReceivedDirectory) (engineapi.StoredDirectory, error) {
		var out engineapi.StoredDirectory
		dir := resolved
		current, err := os.Lstat(dir)
		if resolveErr != nil || statErr != nil || err != nil || !current.IsDir() || !os.SameFile(identity, current) {
			return out, errors.New("custom directory unavailable")
		}
		root, err := os.OpenRoot(dir)
		if err != nil {
			return out, err
		}
		defer func() { _ = root.Close() }()
		stage := ".unic-directory-stage-" + randomID()
		final := "unic-directory-" + randomID()
		journal, err := recordDirectoryStage(dataDir, dir, stage, identity)
		if err != nil {
			return out, err
		}
		if err := root.Mkdir(stage, 0o700); err != nil {
			_ = os.Remove(journal)
			return out, err
		}
		ok := false
		defer func() {
			if ok || root.RemoveAll(stage) == nil {
				_ = os.Remove(journal)
			}
		}()
		filePaths, err := stageDirectoryEntries(ctx, root, stage, in)
		if err != nil {
			return out, err
		}
		if err := ctx.Err(); err != nil {
			return out, err
		}
		if err := root.Rename(stage, final); err != nil {
			return out, err
		}
		ok = true
		return storedDirectory(filepath.Join(dir, final), filePaths, in.Manifest.Roots)
	}
}

func storedDirectory(dir string, filePaths []string, roots []dirapi.Root) (engineapi.StoredDirectory, error) {
	var out engineapi.StoredDirectory
	for _, p := range filePaths {
		out.Files = append(out.Files, receivedPathSource{pathSource{Path: filepath.Join(dir, p)}})
	}
	for i, r := range roots {
		path := filepath.Join(dir, fmt.Sprintf("r%d", i), r.Name)
		if r.Directory {
			st, err := os.Stat(path)
			if err != nil {
				return out, err
			}
			out.Roots = append(out.Roots, localcontent.NewDirectorySource(path, st).PersistentRef())
		} else {
			out.Roots = append(out.Roots, receivedPathSource{pathSource{Path: path}}.PersistentRef())
		}
	}
	return out, nil
}

func stageDirectoryEntries(ctx context.Context, root *os.Root, stage string, in engineapi.ReceivedDirectory) ([]string, error) {
	files := 0
	for _, e := range in.Manifest.Entries {
		if !e.Directory {
			files++
		}
	}
	filePaths := make([]string, files)
	for i := range in.Manifest.Roots {
		sub := fmt.Sprintf("r%d", i)
		if err := root.Mkdir(filepath.Join(stage, sub), 0o700); err != nil {
			return nil, err
		}
	}
	for _, entry := range in.Manifest.Entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		relative := filepath.Join(fmt.Sprintf("r%d", entry.Root), in.Manifest.Roots[entry.Root].Name, filepath.FromSlash(entry.Path))
		target := filepath.Join(stage, relative)
		if entry.Directory {
			if err := root.Mkdir(target, 0o700); err != nil {
				return nil, err
			}
			continue
		}
		if err := writeDirectoryMember(ctx, root, target, in, entry); err != nil {
			return nil, err
		}
		filePaths[entry.File] = relative
	}
	return filePaths, nil
}

func writeDirectoryMember(ctx context.Context, root *os.Root, target string, in engineapi.ReceivedDirectory, entry dirapi.Entry) error {
	r, err := in.OpenFile(entry.File)
	if err != nil {
		return err
	}
	w, err := root.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		_ = r.Close()
		return err
	}
	n, err := io.Copy(w, contextFileReader{ctx: ctx, reader: r})
	_ = r.Close()
	if err == nil {
		err = w.Sync()
	}
	closeErr := w.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if n != entry.Size {
		return errors.New("directory member changed")
	}

	return nil
}
