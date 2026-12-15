package content

import (
	"context"
	"errors"
	"os"
	"slices"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/api/directory"
	"github.com/uniclipboard/unic/engine/internal/fault"
)

func (cs *Store) Paths(ctx context.Context, lease api.LeaseID, dataDir string, reclaim func(int64) bool) ([]string, error) {
	c, _ := cs.Lookup(lease, true)
	if c == nil {
		return nil, fault.New(api.CodeResourceExpired, "directory lease expired")
	}
	defer cs.Drop(c)
	m, failure := Manifest(c)
	if failure != nil {
		return nil, failure
	}
	if m == nil {
		return nil, fault.New(api.CodeUnsupported, "content is not a directory snapshot")
	}
	c.treeMu.Lock()
	defer c.treeMu.Unlock()
	if c.treePaths != nil {
		return slices.Clone(c.treePaths), nil
	}
	created := c.Dir == ""
	if err := cs.ensureContentDir(c); err != nil {
		return nil, fault.New(api.CodeUnavailable, ErrView.Error())
	}
	files := make([]string, len(c.tree.files))
	for i, p := range c.tree.files {
		files[i] = p.Path
	}
	var charge int64
	defer func() {
		if c.treePaths == nil && created && os.Remove(c.Dir) == nil {
			c.Dir = ""
		}
		if charge == 0 {
			return
		}
		if c.treePaths != nil {
			cs.mu.Lock()
			c.owned += charge
			cs.mu.Unlock()
		} else {
			cs.Refund(charge)
		}
	}()
	paths, err := Materialize(ctx, c.Dir, dataDir, m, files, func(out *os.File, entry directory.Entry) error {
		if !cs.ReserveWithReclaim(entry.Size, reclaim) {
			return fault.New(api.CodeResourceExhausted, "not enough directory view storage")
		}
		charge += entry.Size
		r, err := OpenPart(ctx, c.tree.files[entry.File])
		if err != nil {
			return err
		}
		if err := readDirectoryMember(ctx, out, r, entry.Size); err != nil {
			return err
		}
		return nil
	})
	switch {
	case err == nil:
		c.treePaths = paths
		return slices.Clone(paths), nil
	case errors.Is(err, ErrHostPath):
		return nil, fault.New(api.CodeUnsupported, err.Error())
	case errors.Is(err, ErrPayload):
		return nil, fault.New(api.CodeResourceExpired, err.Error())
	case errors.Is(err, ErrStorage), errors.Is(err, ErrView), errors.Is(err, ErrLink):
		return nil, fault.New(api.CodeUnavailable, err.Error())
	default:
		return nil, fault.As(err)
	}
}

// FirstDirectoryPath returns a materialized view if one already exists.
func (c *Object) FirstDirectoryPath() string {
	c.treeMu.Lock()
	defer c.treeMu.Unlock()
	if len(c.treePaths) == 0 {
		return ""
	}
	return c.treePaths[0]
}
