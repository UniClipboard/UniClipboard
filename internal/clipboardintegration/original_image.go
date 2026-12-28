package clipboardintegration

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"hash"
	"io"
	"os"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/clip"
)

// readOriginalImage stages the already-leased bytes for a native pasteboard
// write without building a full Go slice. The returned snapshot owns the file.
func readOriginalImage(ctx context.Context, e Engine, lease engineapi.LeaseID, part engineapi.PartDescriptor) (clip.Part, error) {
	if part.Size <= 0 || part.Size > clip.MaxOriginalImageBytes {
		return clip.Part{}, &engine.Error{Code: engineapi.CodeLimitExceeded, Message: "clipboard image exceeds the size limit"}
	}
	reader, err := e.ReadContent(ctx, lease, part.ID)
	if err != nil {
		return clip.Part{}, err
	}
	defer func() { _ = reader.Close() }()
	unavailable := &engine.Error{Code: engineapi.CodeUnavailable, Message: "cannot stage clipboard image"}
	file, err := os.CreateTemp("", "unic-clipboard-apply-*")
	if err != nil {
		return clip.Part{}, unavailable
	}
	path := file.Name()
	keep := false
	defer func() {
		if !keep {
			_ = os.Remove(path)
		}
	}()
	var dst io.Writer = file
	var digest hash.Hash
	if part.Kind == engineapi.PartRepresentation {
		digest = sha256.New()
		dst = io.MultiWriter(file, digest)
	}
	size, err := io.Copy(dst, io.LimitReader(reader, part.Size+1))
	closeErr := file.Close()
	if err != nil || closeErr != nil || size != part.Size {
		return clip.Part{}, unavailable
	}
	keep = true
	result := clip.Part{Format: part.MIME, Path: path, Size: size}
	if digest != nil {
		result.SHA256 = hex.EncodeToString(digest.Sum(nil))
	}
	return result, nil
}
