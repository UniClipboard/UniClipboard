package landirect

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/zeebo/blake3"
)

const checkpointChunks = 32

type pullClient struct {
	client        HTTPClient
	url           string
	token         string
	stage         *receiverStage
	notify        func(int64)
	beforePublish func() error
	revalidate    bool
}

// Pull verifies and publishes a transfer into the host-managed inbox.
func Pull(ctx context.Context, client HTTPClient, transferID, token string, dest Destination, progress func(int64)) ([]ReceivedRoot, error) {
	if err := validateDestination(dest); err != nil {
		return nil, err
	}
	if !validTransferID(transferID) || token == "" || client == nil {
		return nil, ErrInvalidPayload
	}
	unlock, ok := destinationLock(dest.Dir)
	if !ok {
		return nil, ErrUnavailable
	}
	defer unlock()
	root, err := openDestination(dest)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	if err := checkSpace(root, 0); err != nil {
		return nil, err
	}
	p := pullClient{
		client: client, url: "https://unic.local" + endpointPrefix(transferID), token: token,
		notify: progress, beforePublish: dest.BeforePublish, revalidate: dest.Revalidate,
	}
	entries, err := p.manifest(ctx, dest)
	if err != nil {
		return nil, err
	}
	key, err := ManifestKey(dest.PeerID, entries)
	if err != nil {
		return nil, err
	}
	stage, err := openReceiverStage(root, dest, transferID, key)
	if err != nil {
		return nil, err
	}
	defer stage.close()
	p.stage = stage
	if err := p.resume(ctx, entries); err != nil {
		return nil, err
	}
	if err := checkSpace(root, dest.TotalBytes-stage.state.Verified); err != nil {
		return nil, err
	}
	if err := p.download(ctx, entries); err != nil {
		return nil, err
	}
	return p.publish(ctx, entries)
}

func (p pullClient) request(ctx context.Context, method, subpath string, body io.Reader, verifiedBytes *int64) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, p.url+subpath, body)
	if err != nil {
		return nil, ErrInvalidPayload
	}
	req.Header.Set("Authorization", "Bearer "+p.token)
	if verifiedBytes != nil {
		req.Header.Set(verifiedBytesHeader, strconv.FormatInt(*verifiedBytes, 10))
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := p.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, ErrUnavailable
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		if resp.StatusCode == http.StatusConflict && resp.Header.Get(streamErrHeader) == sourceChanged {
			return nil, ErrSourceChanged
		}
		return nil, ErrUnavailable
	}
	return resp, nil
}

func (p pullClient) manifest(ctx context.Context, dest Destination) ([]Entry, error) {
	var entries []Entry
	index := newManifestIndex()
	for {
		page, err := p.manifestPage(ctx, len(entries))
		if err != nil {
			return nil, err
		}
		if len(page.Entries) == 0 || len(page.Entries) > manifestPageSize ||
			(dest.EntryCount != 0 && len(page.Entries) > dest.EntryCount-len(entries)) {
			return nil, ErrInvalidPayload
		}
		for _, entry := range page.Entries {
			if err := index.add(entry); err != nil {
				return nil, err
			}
			if index.bytes > dest.TotalBytes || index.files > dest.FileCount {
				return nil, ErrInvalidPayload
			}
		}
		entries = append(entries, page.Entries...)
		if page.NextCursor == 0 {
			break
		}
		if page.NextCursor != len(entries) {
			return nil, ErrInvalidPayload
		}
	}
	if index.bytes != dest.TotalBytes || index.files != dest.FileCount ||
		(dest.EntryCount != 0 && len(entries) != dest.EntryCount) {
		return nil, ErrInvalidPayload
	}
	return entries, nil
}

func (p pullClient) manifestPage(ctx context.Context, cursor int) (manifestPage, error) {
	params := "/manifest?cursor=" + strconv.Itoa(cursor) + "&limit=" + strconv.Itoa(manifestPageSize)
	resp, err := p.request(ctx, http.MethodGet, params, nil, nil)
	if err != nil {
		return manifestPage{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	var page manifestPage
	limited := &io.LimitedReader{R: resp.Body, N: maxManifestPage + 1}
	dec := json.NewDecoder(limited)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&page); err != nil {
		return manifestPage{}, ErrInvalidPayload
	}
	if err := dec.Decode(new(any)); !errors.Is(err, io.EOF) || limited.N == 0 {
		return manifestPage{}, ErrInvalidPayload
	}
	return page, nil
}

func (p pullClient) resume(ctx context.Context, entries []Entry) error {
	p.stage.state.Verified = 0
	for _, entry := range entries {
		if entry.Directory {
			if err := ensureStageDirectory(p.stage.tree, entry.Path); err != nil {
				return err
			}
		}
	}
	if err := p.stage.takePriorFiles(entries); err != nil {
		return err
	}
	for _, entry := range entries {
		if !entry.Directory {
			if err := p.verifyCheckpoint(ctx, entry); err != nil {
				return err
			}
		}
	}
	if p.notify != nil && p.stage.state.Verified > 0 {
		p.notify(p.stage.state.Verified)
	}
	return p.stage.save()
}

func ensureStageDirectory(root *os.Root, name string) error {
	if err := root.Mkdir(filepath.FromSlash(name), 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return diskWriteError(err)
	}
	st, err := root.Lstat(filepath.FromSlash(name))
	if err != nil || !st.IsDir() {
		return ErrUnavailable
	}
	return nil
}

func (p pullClient) verifyCheckpoint(ctx context.Context, entry Entry) error {
	checkpoint := p.stage.state.Files[entry.Path]
	blocks := checkpoint.Blocks
	if len(blocks) == 0 {
		return nil
	}
	file, err := p.stage.tree.Open(filepath.FromSlash(entry.Path))
	if err != nil {
		clear(blocks)
		return nil
	}
	defer func() { _ = file.Close() }()
	buf := make([]byte, BufferSize)
	for index, old := range blocks {
		if index < 0 || index >= chunkCount(entry.Size) {
			delete(blocks, index)
			continue
		}
		offset, length := chunkBounds(entry.Size, index)
		if hashBlock(file, offset, length, buf) != old {
			delete(blocks, index)
			continue
		}
		if p.revalidate || checkpoint.TransferID != p.stage.state.ID {
			got, err := p.remoteDigest(ctx, entry.ID, index)
			if err != nil {
				return err
			}
			if got != old {
				delete(blocks, index)
				continue
			}
		}
		p.stage.state.Verified += length
	}
	checkpoint.TransferID = p.stage.state.ID
	p.stage.state.Files[entry.Path] = checkpoint
	return nil
}

func hashBlock(file io.ReaderAt, offset, length int64, buf []byte) string {
	hash := blake3.New()
	n, err := io.CopyBuffer(hash, io.NewSectionReader(file, offset, length), buf)
	if err != nil || n != length {
		return ""
	}
	return hex.EncodeToString(hash.Sum(nil))
}

func chunkURL(id uint32, index int64) string {
	return "/files/" + strconv.FormatUint(uint64(id), 10) + "/chunks/" + strconv.FormatInt(index, 10)
}

func (p pullClient) remoteDigest(ctx context.Context, id uint32, index int64) (string, error) {
	resp, err := p.request(ctx, http.MethodHead, chunkURL(id, index), nil, nil)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	item := resp.Header.Get(chunkHashHeader)
	decoded, err := hex.DecodeString(item)
	if err != nil || len(decoded) != 32 {
		return "", ErrInvalidPayload
	}
	return item, nil
}

func (p pullClient) complete(entry Entry, index int64, digest string) {
	blocks := p.stage.state.Files[entry.Path].Blocks
	if blocks == nil {
		blocks = make(map[int64]string)
		p.stage.state.Files[entry.Path] = fileCheckpoint{Size: entry.Size, MtimeNS: entry.MtimeNS, Blocks: blocks, TransferID: p.stage.state.ID}
	}
	blocks[index] = digest
	_, length := chunkBounds(entry.Size, index)
	p.stage.state.Verified += length
	if p.notify != nil {
		p.notify(p.stage.state.Verified)
	}
}

func (p pullClient) download(ctx context.Context, entries []Entry) error {
	var batch []Entry
	var size int64
	for _, entry := range entries {
		switch {
		case entry.Directory:
			continue
		case entry.Size > SmallFileThreshold:
			if err := p.pullLargeFile(ctx, entry); err != nil {
				return err
			}
		case p.stage.state.Files[entry.Path].Blocks[0] == "":
			if len(batch) == maxBatchFiles || size+entry.Size > maxBatchBytes {
				if err := p.pullBatch(ctx, batch); err != nil {
					return err
				}
				batch, size = batch[:0], 0
			}
			batch = append(batch, entry)
			size += entry.Size
		}
	}
	if len(batch) != 0 {
		return p.pullBatch(ctx, batch)
	}
	return nil
}

func openStageFile(root *os.Root, entry Entry) (*os.File, error) {
	name := filepath.FromSlash(entry.Path)
	info, err := root.Lstat(name)
	if err == nil && !info.Mode().IsRegular() || err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, ErrUnavailable
	}
	file, err := root.OpenFile(name, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, diskWriteError(err)
	}
	if err := file.Truncate(entry.Size); err != nil {
		_ = file.Close()
		return nil, diskWriteError(err)
	}
	return file, nil
}

type chunkResult struct {
	digest string
	index  int64
	err    error
}

func (p pullClient) pullLargeFile(ctx context.Context, entry Entry) error {
	file, err := openStageFile(p.stage.tree, entry)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()
	var batch []int64
	blocks := p.stage.state.Files[entry.Path].Blocks
	n := int64(0)
	for index := int64(0); index < chunkCount(entry.Size); index++ {
		if blocks[index] != "" {
			continue
		}
		batch = append(batch, index)
		if len(batch) != ParallelChunks {
			continue
		}
		err = p.pullWave(ctx, entry, file, batch)
		n += int64(len(batch))
		batch = batch[:0]
		if err != nil || n >= checkpointChunks {
			if stateErr := p.checkpoint(file); stateErr != nil {
				return stateErr
			}
			if err != nil {
				return err
			}
			n = 0
		}
	}
	if len(batch) != 0 {
		err = p.pullWave(ctx, entry, file, batch)
	}
	if stateErr := p.checkpoint(file); stateErr != nil {
		return stateErr
	}
	return err
}

func (p pullClient) checkpoint(file *os.File) error {
	if err := file.Sync(); err != nil {
		return diskWriteError(err)
	}
	return p.stage.save()
}

func (p pullClient) pullWave(ctx context.Context, entry Entry, file *os.File, batch []int64) error {
	var size int64
	for _, index := range batch {
		_, length := chunkBounds(entry.Size, index)
		size += length
	}
	if err := checkSpace(p.stage.inbox, size); err != nil {
		return err
	}
	results := make(chan chunkResult, len(batch))
	verified := p.stage.state.Verified
	for _, index := range batch {
		go func() {
			digest, err := p.fetchChunk(ctx, entry, index, file, verified)
			if errors.Is(err, errHashMismatch) {
				digest, err = p.fetchChunk(ctx, entry, index, file, verified)
			}
			results <- chunkResult{index: index, digest: digest, err: err}
		}()
	}
	var failure error
	for range batch {
		r := <-results
		if r.err != nil {
			if failure == nil || errors.Is(r.err, ErrSourceChanged) {
				failure = r.err
			}
			continue
		}
		p.complete(entry, r.index, r.digest)
	}
	return failure
}

func (p pullClient) fetchChunk(ctx context.Context, entry Entry, index int64, file *os.File, verified int64) (string, error) {
	resp, err := p.request(ctx, http.MethodGet, chunkURL(entry.ID, index), nil, &verified)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	offset, length := chunkBounds(entry.Size, index)
	hash := blake3.New()
	dst := io.MultiWriter(offsetWriter{io.NewOffsetWriter(file, offset)}, hash)
	limited := &io.LimitedReader{R: resp.Body, N: length}
	n, err := io.CopyBuffer(dst, limited, make([]byte, BufferSize))
	if errors.Is(err, ErrDiskFull) || errors.Is(err, ErrUnavailable) {
		return "", err
	}
	tailErr := checkEmpty(resp.Body)
	if resp.Trailer.Get(streamErrHeader) == sourceChanged || resp.Header.Get(streamErrHeader) == sourceChanged {
		return "", ErrSourceChanged
	}
	if err != nil || n != length {
		return "", ErrUnavailable
	}
	if tailErr != nil {
		return "", ErrInvalidPayload
	}
	digest := hex.EncodeToString(hash.Sum(nil))
	if digest != resp.Trailer.Get(chunkHashHeader) {
		return "", errHashMismatch
	}
	return digest, nil
}

type offsetWriter struct{ io.Writer }

func (w offsetWriter) Write(b []byte) (int, error) {
	n, err := w.Writer.Write(b)
	if err != nil {
		return n, diskWriteError(err)
	}
	return n, nil
}

func (p pullClient) pullBatch(ctx context.Context, batch []Entry) error {
	ids := make([]uint32, 0, len(batch))
	var size int64
	for _, entry := range batch {
		ids = append(ids, entry.ID)
		size += entry.Size
	}
	if err := checkSpace(p.stage.inbox, size); err != nil {
		return err
	}
	body, err := json.Marshal(batchRequest{FileIDs: ids})
	if err != nil {
		return ErrInvalidPayload
	}
	verified := p.stage.state.Verified
	resp, err := p.request(ctx, http.MethodPost, "/batch", bytes.NewReader(body), &verified)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	buf := make([]byte, BufferSize)
	var failure error
	for _, entry := range batch {
		digest, err := p.receiveBatchFile(resp.Body, entry, buf)
		if err != nil {
			failure = err
			break
		}
		p.complete(entry, 0, digest)
	}
	if failure == nil {
		failure = checkEmpty(resp.Body)
	}
	if resp.Trailer.Get(streamErrHeader) == sourceChanged {
		failure = ErrSourceChanged
	}
	if err := p.stage.save(); err != nil {
		return err
	}
	return failure
}

func (p pullClient) receiveBatchFile(body io.Reader, entry Entry, buf []byte) (string, error) {
	var header [13]byte
	if _, err := io.ReadFull(body, header[:]); err != nil {
		return "", ErrUnavailable
	}
	if binary.BigEndian.Uint32(header[:4]) != entry.ID {
		return "", ErrInvalidPayload
	}
	if header[4] == 1 {
		return "", ErrSourceChanged
	}
	if header[4] != 0 || binary.BigEndian.Uint64(header[5:]) != uint64(entry.Size) {
		return "", ErrInvalidPayload
	}
	file, err := openStageFile(p.stage.tree, entry)
	if err != nil {
		return "", err
	}
	defer func() { _ = file.Close() }()
	hash := blake3.New()
	limited := &io.LimitedReader{R: body, N: entry.Size}
	n, err := io.CopyBuffer(io.MultiWriter(offsetWriter{file}, hash), limited, buf)
	if err != nil {
		if errors.Is(err, ErrDiskFull) || errors.Is(err, ErrUnavailable) {
			return "", err
		}
		return "", ErrUnavailable
	}
	var remote [32]byte
	if _, err := io.ReadFull(body, remote[:]); n != entry.Size || err != nil {
		return "", ErrUnavailable
	}
	digest := hash.Sum(nil)
	if !bytes.Equal(digest, remote[:]) {
		return "", errHashMismatch
	}
	if err := file.Sync(); err != nil {
		return "", diskWriteError(err)
	}
	return hex.EncodeToString(digest), nil
}

type publishedEntry struct {
	root ReceivedRoot
	info os.FileInfo
}

func (p pullClient) publish(ctx context.Context, entries []Entry) ([]ReceivedRoot, error) {
	var published []publishedEntry
	for _, entry := range entries {
		if strings.ContainsRune(entry.Path, '/') {
			continue
		}
		info, err := p.stage.tree.Lstat(entry.Path)
		if err != nil {
			p.rollbackPublished(published)
			return nil, ErrUnavailable
		}
		name, err := p.publishRoot(ctx, entry.Path)
		if err != nil {
			p.rollbackPublished(published)
			return nil, err
		}
		published = append(published, publishedEntry{
			root: ReceivedRoot{
				Name: entry.Path, Directory: entry.Directory,
				Path: filepath.Join(p.stage.state.Dir, name),
			},
			info: info,
		})
	}
	p.stage.finish()
	roots := make([]ReceivedRoot, 0, len(published))
	for _, entry := range published {
		roots = append(roots, entry.root)
	}
	return roots, nil
}

func (p pullClient) rollbackPublished(entries []publishedEntry) {
	for _, entry := range entries {
		base := filepath.Base(entry.root.Path)
		current, err := p.stage.inbox.Lstat(base)
		if err == nil && os.SameFile(entry.info, current) {
			_ = renameNoReplace(p.stage.inbox, base, p.stage.tree, entry.root.Name)
		}
	}
}

func (p pullClient) publishRoot(ctx context.Context, original string) (string, error) {
	name := original
	for n := 1; ; n++ {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if p.beforePublish != nil {
			if err := p.beforePublish(); err != nil {
				return "", err
			}
		}
		err := renameNoReplace(p.stage.tree, original, p.stage.inbox, name)
		if err == nil {
			return name, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return "", diskWriteError(err)
		}
		name = collisionName(original, n)
	}
}

func collisionName(original string, n int) string {
	extension := path.Ext(original)
	stem := strings.TrimSuffix(original, extension)
	if stem == "" {
		stem, extension = extension, ""
	}
	suffix := " (" + strconv.Itoa(n) + ")"
	if len(suffix)+len(extension) >= 255 {
		stem, extension = original, ""
	}
	for len(stem)+len(suffix)+len(extension) > 255 {
		_, size := utf8.DecodeLastRuneInString(stem)
		stem = stem[:len(stem)-size]
	}
	return stem + suffix + extension
}
