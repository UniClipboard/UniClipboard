package main

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"

	"github.com/uniclipboard/unic/e2e/realconfig"
)

func controllerLab(path string, benchmark, shared bool) (lab, error) {
	if !benchmark {
		return readLab(path)
	}
	return realconfig.Benchmark(path, shared)
}

func (c *controller) captureSource(ctx context.Context) (sourceIdentity, error) {
	if _, err := os.Stat(filepath.Join(c.source, ".git")); c.benchmarkLab == "" || !os.IsNotExist(err) {
		c.snapshot = filepath.Join(c.private, "source")
		fmt.Println("SNAPSHOT freezing build inputs")
		return freezeSource(ctx, c.source, c.snapshot)
	}
	// The outer benchmark owns the frozen tree. Use the same exit check as
	// Git capture without creating or modifying a repository in that tree.
	c.snapshot = c.source
	source := sourceIdentity{Files: map[string]string{}}
	err := filepath.WalkDir(c.snapshot, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if !entry.Type().IsRegular() {
			return errors.New("unexpected frozen source entry")
		}
		name, err := filepath.Rel(c.snapshot, path)
		if err != nil {
			return err
		}
		sha, _, err := fileSHA(path)
		if err != nil {
			return err
		}
		source.Files[filepath.ToSlash(name)] = sha
		return nil
	})
	return source, err
}

// The nonce and per-node proofs are private to one benchmark invocation.
// Neither is part of the run ID, public hello evidence, or process arguments.
type deviceGroup struct {
	Nonce  []byte
	Proofs map[string]string
}

func (w *worker) benchmarkIdentity(raw json.RawMessage) (string, error) {
	nonce, err := decodeValue[[]byte](raw)
	if err != nil || len(nonce) != sha256.Size {
		return "", errors.New("invalid benchmark nonce")
	}
	id, _, err := machineInfo(w.root)
	if err != nil || id == "" {
		return "", errors.New("machine probe failed")
	}
	mac := hmac.New(sha256.New, nonce)
	mac.Write([]byte(id))
	return hex.EncodeToString(mac.Sum(nil)), nil
}

func (c *controller) verifyBenchmarkDevices(ctx context.Context) error {
	path := filepath.Join(filepath.Dir(c.benchmarkLab), "device-group.json")
	var group deviceGroup
	data, err := os.ReadFile(path)
	first := os.IsNotExist(err)
	switch {
	case first:
		group.Nonce = make([]byte, sha256.Size)
		if _, err := rand.Read(group.Nonce); err != nil {
			return err
		}
	case err != nil || json.Unmarshal(data, &group) != nil || len(group.Nonce) != sha256.Size:
		return errors.New("invalid private benchmark group")
	}
	proofs := make(map[string]string, len(c.nodes))
	for _, n := range c.nodes {
		var proof string
		if err := n.call(ctx, "benchmark-identity", group.Nonce, &proof); err != nil || len(proof) != 2*sha256.Size {
			return errors.New("benchmark device verification failed")
		}
		proofs[n.name] = proof
	}
	if !first {
		if !maps.Equal(group.Proofs, proofs) {
			return errors.New("benchmark device changed between rounds")
		}
		return nil
	}
	group.Proofs = proofs
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return errors.New("cannot create private benchmark group")
	}
	return errors.Join(json.NewEncoder(f).Encode(group), f.Close())
}
