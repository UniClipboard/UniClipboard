// Package desktopimage defines the signed installation identity shared by the
// desktop builder and the two role images. Full file hashes remain on the wire.
package desktopimage

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
)

const Receipt = "unic-desktop.roles"

func Names(target string) [2]string {
	if target == "windows" {
		return [2]string{"unic-desktop.exe", "unic-helper.exe"}
	}
	return [2]string{"unic-desktop", "unic-helper"}
}

func ReceiptPath(bin, target string) string {
	if target == "darwin" && filepath.Base(bin) == "MacOS" && filepath.Base(filepath.Dir(bin)) == "Contents" {
		return filepath.Join(filepath.Dir(bin), "Resources", Receipt)
	}
	return filepath.Join(bin, Receipt)
}

var errFormat = errors.New("invalid desktop executable format")

// Digests reads the image once. The first digest identifies every installed
// byte. The second authenticates the build across native distribution signing.
// Signers change their own metadata in the header and append a signature.
func Digests(file *os.File, target string) (string, string, error) {
	raw := sha256.New()
	if target == "" || target == "linux" {
		if _, err := io.Copy(raw, file); err != nil {
			return "", "", err
		}
		sum := hex.EncodeToString(raw.Sum(nil))
		return sum, sum, nil
	}
	st, err := file.Stat()
	if err != nil {
		return "", "", err
	}
	// Go emits a small load-command / optional-header table for both supported
	// 64-bit architectures. Bound untrusted sizes before reading any fields.
	header := make([]byte, 32*1024)
	if _, err = io.ReadFull(file, header); err != nil {
		return "", "", err
	}
	raw.Write(header)
	var end int64
	switch target {
	case "darwin":
		end = machContent(header, st.Size())
	case "windows":
		end = peContent(header, st.Size())
	default:
		return "", "", errFormat
	}
	if end < int64(len(header)) || end > st.Size() {
		return "", "", errFormat
	}
	code := sha256.New()
	code.Write(header)
	if _, err = io.CopyN(io.MultiWriter(raw, code), file, end-int64(len(header))); err != nil {
		return "", "", err
	}
	if _, err = io.Copy(raw, file); err != nil {
		return "", "", err
	}
	return hex.EncodeToString(raw.Sum(nil)), hex.EncodeToString(code.Sum(nil)), nil
}

var little = binary.LittleEndian

// A thin, already ad-hoc signed Mach-O has a terminal LC_CODE_SIGNATURE.
// Re-signing can resize the signature and its containing __LINKEDIT segment.
// Keep the signature offset, segment offsets and every instruction in the seal.
func machContent(header []byte, size int64) int64 {
	if little.Uint32(header) != 0xfeedfacf {
		return -1
	}
	n := little.Uint32(header[20:])
	if n > uint32(len(header)-32) {
		return -1
	}
	commands := header[32 : 32+n]
	var end int64
	var linkEdit bool
	for len(commands) > 0 {
		if len(commands) < 8 {
			return -1
		}
		length := little.Uint32(commands[4:])
		if length < 8 || length > uint32(len(commands)) {
			return -1
		}
		cmd := commands[:length]
		switch little.Uint32(cmd) {
		case 0x19: // LC_SEGMENT_64
			if length < 72 {
				return -1
			}
			if string(cmd[8:24]) == "__LINKEDIT\x00\x00\x00\x00\x00\x00" {
				if linkEdit || little.Uint64(cmd[40:])+little.Uint64(cmd[48:]) != uint64(size) {
					return -1
				}
				linkEdit = true
				clear(cmd[32:40]) // vmsize
				clear(cmd[48:56]) // filesize
			}
		case 0x1d: // LC_CODE_SIGNATURE
			if length != 16 || end != 0 {
				return -1
			}
			end = int64(little.Uint32(cmd[8:]))
			if end+int64(little.Uint32(cmd[12:])) != size {
				return -1
			}
			clear(cmd[12:16])
		}
		commands = commands[length:]
	}
	if !linkEdit {
		return -1
	}
	return end
}

// PE32+ signing updates CheckSum and IMAGE_DIRECTORY_ENTRY_SECURITY. The
// certificate table uses a file offset, unlike the other data directories.
// Only a terminal, aligned table may be excluded from the build digest.
func peContent(header []byte, size int64) int64 {
	off := little.Uint32(header[0x3c:])
	if string(header[:2]) != "MZ" || off > uint32(len(header)-24-152) || string(header[off:off+4]) != "PE\x00\x00" {
		return -1
	}
	optional := header[off+24:]
	if little.Uint16(optional) != 0x20b || little.Uint32(optional[108:]) < 5 {
		return -1
	}
	clear(optional[64:68])
	entry := optional[144:152]
	start, n := int64(little.Uint32(entry)), int64(little.Uint32(entry[4:]))
	if start == 0 && n == 0 {
		return size
	}
	if start%8 != 0 || n < 8 || start+n != size {
		return -1
	}
	clear(entry)
	return start
}
