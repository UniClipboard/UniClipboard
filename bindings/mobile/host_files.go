package mobile

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/localcontent"
)

const (
	mobileReceivedRef   = "mobile-received:"
	mobileDescriptorRef = "mobile-descriptor:"
)

var errMobileFileUnavailable = errors.New("the mobile file is unavailable")

// FileDescriptorResolver opens a fresh, seekable descriptor for a host-owned
// reference, transferring descriptor ownership to the binding on success.
// Each reference must remain resolvable across application restarts.
type FileDescriptorResolver interface {
	OpenFileDescriptor(reference string) (int, error)
}

type mobileFileSources struct {
	inbox    string
	resolver FileDescriptorResolver
}

func (s mobileFileSources) configure(opts *engine.Options, extensionMode bool) {
	opts.ResolveFileRef = s.resolve
	if !extensionMode {
		opts.LANDirectDestination = s.destination
	}
}

func (s mobileFileSources) resolve(ref string) engineapi.FileSource {
	if name, ok := strings.CutPrefix(ref, mobileReceivedRef); ok {
		return s.received(name)
	}
	if token, ok := strings.CutPrefix(ref, mobileDescriptorRef); ok && token != "" && s.resolver != nil {
		return descriptorSource{resolver: s.resolver, token: token}
	}
	return nil
}

func (s mobileFileSources) received(name string) engineapi.PersistentFileSource {
	if !filepath.IsLocal(name) || name == "." || filepath.Base(name) != name {
		return nil
	}
	current, err := os.Lstat(s.inbox)
	if err != nil || !current.IsDir() {
		return nil
	}
	path := filepath.Join(s.inbox, name)
	info, err := os.Lstat(path)
	if err != nil {
		return nil
	}
	ref := mobileReceivedRef + name
	switch {
	case info.IsDir():
		return mobileReceivedDirectory{DirectorySource: localcontent.NewDirectorySource(path, info), ref: ref}
	case info.Mode().IsRegular():
		return mobileReceivedFile{Path: path, ref: ref}
	default:
		return nil
	}
}

func (s mobileFileSources) destination() (engineapi.LANDirectDestination, error) {
	if err := os.MkdirAll(s.inbox, 0o700); err != nil {
		return engineapi.LANDirectDestination{}, errMobileFileUnavailable
	}
	identity, err := os.Lstat(s.inbox)
	if err != nil || !identity.IsDir() {
		return engineapi.LANDirectDestination{}, errMobileFileUnavailable
	}
	return engineapi.LANDirectDestination{
		Directory: s.inbox,
		Identity:  identity,
		Adopt: func(path string, directory bool) (engineapi.PersistentFileSource, error) {
			current, err := os.Lstat(s.inbox)
			if err != nil || !os.SameFile(current, identity) || filepath.Dir(path) != s.inbox {
				return nil, errMobileFileUnavailable
			}
			source := s.received(filepath.Base(path))
			_, isDirectory := source.(engineapi.DirectorySource)
			if source == nil || directory != isDirectory {
				return nil, errMobileFileUnavailable
			}
			return source, nil
		},
	}, nil
}

type mobileReceivedFile struct {
	localcontent.PathSource
	ref string
}

func (s mobileReceivedFile) PersistentRef() string { return s.ref }

type mobileReceivedDirectory struct {
	*localcontent.DirectorySource
	ref string
}

func (s mobileReceivedDirectory) PersistentRef() string { return s.ref }

type descriptorSource struct {
	resolver FileDescriptorResolver
	token    string
}

func (s descriptorSource) PersistentRef() string { return mobileDescriptorRef + s.token }

func (s descriptorSource) Open(ctx context.Context) (io.ReadCloser, engineapi.FileMeta, error) {
	if err := ctx.Err(); err != nil {
		return nil, engineapi.FileMeta{}, err
	}
	fd, err := s.resolver.OpenFileDescriptor(s.token)
	if err != nil || fd < 0 {
		return nil, engineapi.FileMeta{}, errMobileFileUnavailable
	}
	file := os.NewFile(uintptr(fd), "mobile file")
	if file == nil {
		return nil, engineapi.FileMeta{}, errMobileFileUnavailable
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		_ = file.Close()
		return nil, engineapi.FileMeta{}, errMobileFileUnavailable
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		_ = file.Close()
		return nil, engineapi.FileMeta{}, errMobileFileUnavailable
	}
	return file, engineapi.FileMeta{Size: info.Size(), Version: strconv.FormatInt(info.ModTime().UnixNano(), 10)}, nil
}

// ImportFileReference imports a native file without copying it into history storage.
func (m *Engine) ImportFileReference(displayName, mime string, size int64, reference string) (string, error) {
	if m.files.resolver == nil || reference == "" {
		return "", wrapErr(&engine.Error{Code: engineapi.CodeInvalidArgument, Message: "missing mobile file reference"})
	}
	handle, err := m.e.ImportContent(context.Background(), engineapi.ContentInput{Files: []engineapi.FileInput{{
		Name: displayName, MIME: mime, Size: size,
		Source: descriptorSource{resolver: m.files.resolver, token: reference},
	}}})
	if err != nil {
		return "", wrapErr(err)
	}
	return marshalJSON(handle)
}
