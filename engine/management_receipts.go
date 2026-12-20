package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/plugin"
)

// Persist an explicit allowlist. Never marshal requests, display steps or snapshots.
// A running mutation is recorded as interrupted before its first external effect.
type managementReceipt struct {
	Owner                        [32]byte
	Run, Subject, Status, Effect string
	Revision                     uint64
	Until                        time.Time
}

func (s *managementSubject) restore(root string, id api.PluginID) error {
	key := sha256.Sum256([]byte(id))
	s.file = filepath.Join(root, "management-"+hex.EncodeToString(key[:])+".json")
	raw, err := os.ReadFile(s.file)
	if os.IsNotExist(err) {
		return nil
	}
	var list []managementReceipt
	if err != nil || json.Unmarshal(raw, &list) != nil || len(list) > 256 {
		return managementError(api.CodeUnavailable)
	}
	for _, item := range list {
		if time.Now().After(item.Until) {
			continue
		}
		s.runs[item.Run] = &managementRun{owner: item.Owner, deadline: item.Until, snapshot: api.ManagementSnapshot{
			Run: item.Run, Subject: item.Subject, Revision: item.Revision, ManagementResult: plugin.ManagementResult{Status: item.Status, Effect: item.Effect},
		}}
	}
	return nil
}

func (s *managementSubject) save() error {
	list := make([]managementReceipt, 0, len(s.runs))
	for _, r := range s.runs {
		v := r.snapshot
		item := managementReceipt{Owner: r.owner, Run: v.Run, Subject: v.Subject, Revision: v.Revision, Status: v.Status, Effect: v.Effect, Until: r.deadline}
		if item.Status == "running" {
			item.Status = "interrupted"
			item.Effect = "unknown"
			item.Until = time.Now().Add(24 * time.Hour)
			item.Revision++
		}
		if time.Now().Before(item.Until) {
			list = append(list, item)
		}
	}
	f, err := os.CreateTemp(filepath.Dir(s.file), ".management-*")
	if err != nil {
		return managementError(api.CodeUnavailable)
	}
	defer func() { _ = os.Remove(f.Name()) }()
	err = json.NewEncoder(f).Encode(list)
	if err == nil {
		err = f.Sync()
	}
	if f.Close() != nil || err != nil || os.Rename(f.Name(), s.file) != nil {
		return managementError(api.CodeUnavailable)
	}
	return nil
}
