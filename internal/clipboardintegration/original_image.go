package clipboardintegration

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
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
	digest := sha256.New()
	size, err := io.Copy(io.MultiWriter(file, digest), io.LimitReader(reader, part.Size+1))
	closeErr := file.Close()
	if err != nil || closeErr != nil || size != part.Size {
		return clip.Part{}, unavailable
	}
	keep = true
	return clip.Part{Format: part.MIME, Path: path, Size: size, SHA256: hex.EncodeToString(digest.Sum(nil))}, nil
}
