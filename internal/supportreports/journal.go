package supportreports

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Only this private file contains the owner key. The frozen request is never
// serialized. One file per operation avoids replacing unrelated receipts.
type diskRecord struct {
	Key       string
	CreatedAt time.Time
	Receipt   Receipt
	Deleting  bool
	Waits     delays
}

func (r Record) filename() string {
	sum := sha256.Sum256([]byte(r.key))
	return hex.EncodeToString(sum[:]) + ".json"
}

const journal = "support-reports"

func (c *Client) directory(create bool) (*os.Root, error) {
	base, err := os.OpenRoot(c.ownerDirectory)
	if err != nil {
		return nil, err
	}
	defer func() { _ = base.Close() }()
	if create {
		if err = base.Mkdir(journal, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
			return nil, err
		}
		if err := syncDirectory(base); err != nil {
			return nil, err
		}
	}
	info, err := base.Lstat(journal)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, ErrStorage
	}
	root, err := base.OpenRoot(journal)
	if err != nil {
		return nil, err
	}
	actual, err := root.Stat(".")
	if err != nil || !os.SameFile(actual, info) {
		_ = root.Close()
		return nil, ErrStorage
	}
	return root, nil
}

func (c *Client) save(r Record) error {
	root, err := c.directory(true)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	name := r.filename()
	tmp := name + ".pending"
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = root.Remove(tmp) }()
	err = json.NewEncoder(f).Encode(diskRecord{Key: r.key, CreatedAt: r.CreatedAt, Receipt: r.Receipt, Deleting: r.Deleting, Waits: r.waits})
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return commitRecord(root, tmp, name)
}

func (c *Client) forget(r Record) error {
	root, err := c.directory(false)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	if err := root.Remove(r.filename()); err != nil {
		return err
	}
	return syncDirectory(root)
}

var keyPattern = regexp.MustCompile(`^[1-9]\d{0,11}\.[0-9a-f]{64}$`)

func loadRecord(root *os.Root, name string) (Record, error) {
	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 1024 {
		return Record{}, ErrStorage
	}
	f, err := root.Open(name)
	if err != nil {
		return Record{}, err
	}
	defer func() { _ = f.Close() }()
	current, err := f.Stat()
	if err != nil || !os.SameFile(info, current) {
		return Record{}, ErrStorage
	}
	data, err := io.ReadAll(io.LimitReader(f, 1025))
	var d diskRecord
	if err != nil || json.Unmarshal(data, &d) != nil || !keyPattern.MatchString(d.Key) {
		return Record{}, ErrStorage
	}
	issued, _, _ := strings.Cut(d.Key, ".")
	unix, err := strconv.ParseInt(issued, 10, 64)
	r := Record{Receipt: d.Receipt, CreatedAt: d.CreatedAt, key: d.Key, Deleting: d.Deleting, waits: d.Waits}
	if err != nil || d.CreatedAt.Unix() != unix || r.filename() != name || r.ID != "" && (!idPattern.MatchString(r.ID) || r.Deleting || r.Expires.Sub(r.Received) != lifetime) {
		return Record{}, ErrStorage
	}
	return r, nil
}

func (c *Client) History() ([]Record, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	root, err := c.directory(false)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, ErrStorage
	}
	defer func() { _ = root.Close() }()
	files, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return nil, ErrStorage
	}
	var history []Record
	for _, f := range files {
		if strings.HasSuffix(f.Name(), ".json.pending") {
			_ = root.Remove(f.Name())
			continue
		}
		if !strings.HasSuffix(f.Name(), ".json") {
			continue
		}
		r, err := loadRecord(root, f.Name())
		if err != nil {
			return nil, ErrStorage
		}
		expires := r.Expires
		if expires.IsZero() {
			expires = time.Unix(r.CreatedAt.Unix()+900, 0).Add(lifetime)
		}
		// A fast device clock must not remove the owner's ability to delete
		// while support can still read the report on the server.
		if !expires.Add(maxClockLead).After(time.Now()) {
			if err = root.Remove(f.Name()); err != nil {
				return nil, ErrStorage
			}
			continue
		}
		history = append(history, r)
	}
	slices.SortFunc(history, func(a, b Record) int { return b.CreatedAt.Compare(a.CreatedAt) })
	return history, nil
}
