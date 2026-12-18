//go:build unic_split

package desktopprocess

import (
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sync"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopimage"
)

// Paired requires verified role ownership by the installed launcher and companion.
const Paired = true

// The Desktop builder embeds a new public key in both images before signing
// them. A detached signature authenticates their build digests in fixed
// desktop, helper order. Only public material travels with the installation.
var pairPublicKey string

type image struct {
	path string
	imageDigests
	stamp fileStamp
}

type installation struct {
	members [2]image
	receipt string
	stamp   fileStamp
}

var installedPair = sync.OnceValues(loadPair)

var errInstallation = errors.New("invalid desktop role installation")

func installedStamp(path string) (fileStamp, bool) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return fileStamp{}, false
	}
	return statFileStamp(path)
}

func loadPair() (installation, error) {
	var pair installation
	public, err := hex.DecodeString(pairPublicKey)
	if err != nil || len(public) != ed25519.PublicKeySize {
		return pair, errInstallation
	}
	path, _, err := selfExecutable()
	if err != nil {
		return pair, err
	}
	dir := filepath.Dir(path)
	pair.receipt = desktopimage.ReceiptPath(dir, runtime.GOOS)
	stamp, ok := installedStamp(pair.receipt)
	if !ok || stamp.size != ed25519.SignatureSize {
		return pair, errInstallation
	}
	pair.stamp = stamp
	file, err := openReceipt(pair.receipt)
	if err != nil {
		return pair, errInstallation
	}
	defer func() { _ = file.Close() }()
	if cur, ok := fdFileStamp(file); !ok || cur != stamp {
		return pair, errInstallation
	}
	var sig [ed25519.SignatureSize]byte
	if _, err = io.ReadFull(file, sig[:]); err != nil {
		return pair, errInstallation
	}
	for i, name := range desktopimage.Names(runtime.GOOS) {
		member, err := installedImage(filepath.Join(dir, name))
		if err != nil {
			return pair, err
		}
		pair.members[i] = member
	}
	if !samePath(path, pair.members[0].path) && !samePath(path, pair.members[1].path) {
		return pair, errInstallation
	}
	if !ed25519.Verify(public, []byte(pair.members[0].build+pair.members[1].build), sig[:]) {
		return pair, errInstallation
	}
	return pair, nil
}

func installedImage(path string) (image, error) {
	meta, err := os.Lstat(path)
	if err != nil || !meta.Mode().IsRegular() || (runtime.GOOS != "windows" && meta.Mode().Perm()&0o111 == 0) {
		return image{}, errInstallation
	}
	if samePath(path, self.path) && self.hasStamp {
		return image{path, self.imageDigests, self.stamp}, nil
	}
	digest, stamp, ok, err := hashFileWithStamp(path)
	if err != nil || !ok {
		return image{}, errInstallation
	}
	return image{path, digest, stamp}, nil
}

func currentPair() ([2]image, error) {
	pair, err := installedPair()
	if err != nil {
		return pair.members, err
	}
	if stamp, ok := installedStamp(pair.receipt); !ok || stamp != pair.stamp {
		return pair.members, errors.New("desktop role receipt changed")
	}
	for _, member := range pair.members {
		if stamp, ok := installedStamp(member.path); !ok || stamp != member.stamp {
			return pair.members, errors.New("desktop installation changed; restart the application")
		}
	}
	return pair.members, nil
}

func roleOwner(info Info) (Info, error) {
	pair, err := currentPair()
	if err != nil {
		return Info{}, err
	}
	member := pair[0]
	if info.Role == Helper {
		member = pair[1]
	}
	info.BinaryPath, info.BinarySHA256 = member.path, member.hash
	return info, nil
}

// The server accepts a caller from either pinned image. A client accepts only
// the image selected for the target role. Both directions also check the PID,
// role, canonical profile and digest in the authenticated connection.
func verifyInstalledPeer(expected *Info, path string, server bool) error {
	pair, err := currentPair()
	if err != nil {
		return err
	}
	for _, member := range pair {
		if !samePath(path, member.path) {
			continue
		}
		if server {
			expected.BinaryPath, expected.BinarySHA256 = member.path, member.hash
			return nil
		}
		if samePath(member.path, expected.BinaryPath) && member.hash == expected.BinarySHA256 {
			return nil
		}
	}
	return errors.New("desktop IPC peer executable mismatch")
}
