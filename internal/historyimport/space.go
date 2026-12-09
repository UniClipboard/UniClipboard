package historyimport

import "errors"

func checkTargetSpace(path string, bytes int64) error {
	if bytes <= 0 {
		return nil
	}
	free, err := availableBytes(path)
	if err != nil {
		return errors.New("cannot check destination free space")
	}
	reserve := int64(8 << 20)
	reserve += min(bytes/20, 64<<20)
	if bytes > int64(^uint64(0)>>1)-reserve || free < uint64(bytes+reserve) {
		return errors.New("insufficient destination free space for import")
	}
	return nil
}
