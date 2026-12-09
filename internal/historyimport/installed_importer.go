package historyimport

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"

	"github.com/BurntSushi/toml"

	"github.com/uniclipboard/unic/internal/pluginproc"
	"github.com/uniclipboard/unic/plugin"
)

var installedImporterID = regexp.MustCompile(`^[a-z][a-z0-9]*(\.[a-z][a-z0-9_-]*)+$`)
var installedImporterCommit = regexp.MustCompile(`^[a-f0-9]{40}$`)
var installedImporterHash = regexp.MustCompile(`^[a-f0-9]{64}$`)

type importerPin struct {
	Commit   string `json:"commit"`
	Manifest string `json:"manifest_sha256"`
	Digest   string `json:"sha256"`
	Version  string `json:"version"`
	API      int    `json:"api_version"`
	GOOS     string `json:"goos"`
	GOARCH   string `json:"goarch"`
}

type importerManifest struct {
	ManifestVersion    int                  `toml:"manifest_version"`
	ID                 string               `toml:"id"`
	Version            string               `toml:"version"`
	APIVersion         int                  `toml:"api_version"`
	Kind               string               `toml:"kind"`
	Capabilities       []string             `toml:"capabilities"`
	SettingsSHA256     string               `toml:"settings_sha256"`
	ProcessorStage     string               `toml:"processor_stage"`
	TransportKind      string               `toml:"transport_kind"`
	ExternalChannels   bool                 `toml:"external_channels"`
	RemoteRevocation   bool                 `toml:"remote_revocation"`
	Events             []string             `toml:"events"`
	Actions            []plugin.ActionSpec  `toml:"actions"`
	Enricher           *plugin.EnricherSpec `toml:"enricher"`
	ImageFilesAsImages bool                 `toml:"image_files_as_images"`
	DefaultChannel     string               `toml:"default_channel"`
}

// newInstalledImporter resolves one locked installed Go importer. It never
// starts a process; Init stages and verifies the executable before execution.
// root is the ordinary plugin directory, alongside installed/.
func newInstalledImporter(root, id, workDir string) (plugin.Importer, error) {
	if root == "" || len(id) > 128 || !installedImporterID.MatchString(id) || !filepath.IsAbs(workDir) {
		return nil, errors.New("invalid importer selection")
	}
	info, err := os.Lstat(workDir)
	if err != nil || !info.IsDir() || runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		return nil, errors.New("importer work directory unavailable")
	}
	installed := filepath.Join(filepath.Dir(root), "installed")
	lockRoot, err := os.OpenRoot(installed)
	if err != nil {
		return nil, errors.New("importer is not installed")
	}
	defer func() { _ = lockRoot.Close() }()
	rawLock, err := readImporterFile(lockRoot, "installed.lock", 1<<20)
	if err != nil {
		return nil, errors.New("importer installation lock unavailable")
	}
	var pins map[string]importerPin
	if json.Unmarshal(rawLock, &pins) != nil {
		return nil, errors.New("invalid importer installation lock")
	}
	pin, ok := pins[id]
	if !ok || !installedImporterCommit.MatchString(pin.Commit) || !installedImporterHash.MatchString(pin.Manifest) || !installedImporterHash.MatchString(pin.Digest) ||
		pin.GOOS != runtime.GOOS || pin.GOARCH != runtime.GOARCH {
		return nil, errors.New("importer is not installed for this platform")
	}
	version := filepath.Join(installed, id, pin.Commit)
	versionRoot, err := os.OpenRoot(version)
	if err != nil {
		return nil, errors.New("importer version unavailable")
	}
	defer func() { _ = versionRoot.Close() }()
	rawManifest, err := readImporterFile(versionRoot, "spec.toml", 1<<20)
	if err != nil || importerDigest(rawManifest) != pin.Manifest {
		return nil, errors.New("importer manifest mismatch")
	}
	var manifest importerManifest
	if _, err := toml.Decode(string(rawManifest), &manifest); err != nil || manifest.ManifestVersion != 1 || manifest.ID != id || manifest.Version != pin.Version ||
		manifest.APIVersion != pin.API || manifest.APIVersion != 1 || manifest.Kind != "go" || !slices.Equal(manifest.Capabilities, []string{plugin.CapHistoryImporter}) ||
		manifest.ProcessorStage != "" || manifest.TransportKind != "" || manifest.ExternalChannels || manifest.RemoteRevocation ||
		len(manifest.Events) != 0 || len(manifest.Actions) != 0 || manifest.Enricher != nil || manifest.ImageFilesAsImages || manifest.DefaultChannel != "" {
		return nil, errors.New("invalid importer manifest")
	}
	name := "plugin"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	program := filepath.Join("bin", name)
	stat, err := versionRoot.Lstat(program)
	if err != nil || !stat.Mode().IsRegular() || stat.Size() <= 0 || stat.Size() > 128<<20 {
		return nil, errors.New("importer executable unavailable")
	}
	client := pluginproc.New(pluginproc.Spec{Path: filepath.Join(version, program), SHA256: pin.Digest, Dir: workDir,
		Expected: plugin.Spec{ID: id, Version: manifest.Version, APIVersion: manifest.APIVersion,
			SettingsSHA256: manifest.SettingsSHA256, Capabilities: []string{plugin.CapHistoryImporter}}}, pluginproc.Options{})
	importer, ok := client.(plugin.Importer)
	if !ok {
		return nil, errors.New("importer client unavailable")
	}
	return importer, nil
}

func readImporterFile(root *os.Root, path string, limit int64) ([]byte, error) {
	info, err := root.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return nil, errors.New("invalid installed importer file")
	}
	f, err := root.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	raw, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(raw)) > limit {
		return nil, errors.New("invalid installed importer file")
	}
	return raw, nil
}

func importerDigest(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
