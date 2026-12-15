package runtime

import (
	"context"
	"encoding/binary"
	"errors"
)

// MetaStore persists the durable peer runtime generation counter.
type MetaStore interface {
	Meta(key string) ([]byte, error)
	SetMetaDurable(ctx context.Context, key string, value []byte) error
}

// AdvanceGeneration runs under the exclusive data-directory lock and Runtime's
// publication boundary. A generation is used only after the new value is stored.
func AdvanceGeneration(ctx context.Context, st MetaStore) (uint64, error) {
	const key = "identity.runtime_generation"
	raw, err := st.Meta(key)
	if err != nil {
		return 0, err
	}
	generation := uint64(1)
	if raw != nil {
		if len(raw) != 8 {
			return 0, errors.New("invalid stored runtime generation")
		}
		generation = binary.BigEndian.Uint64(raw)
		if generation == 0 {
			return 0, errors.New("invalid stored runtime generation")
		}
		generation++
		if generation == 0 {
			return 0, errors.New("runtime generation exhausted")
		}
	}
	if err := st.SetMetaDurable(ctx, key, binary.BigEndian.AppendUint64(nil, generation)); err != nil {
		return 0, err
	}
	return generation, nil
}
