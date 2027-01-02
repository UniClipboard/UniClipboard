package mobilebench

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
)

func (lab *Lab) androidReceiver(ctx context.Context, side, dir string) (endpoint, error) {
	script := filepath.Join(filepath.Dir(lab.round), "sync.mjs")
	call := func(ctx context.Context, action string) (string, error) {
		if !lab.ownsAVD(ctx) {
			return "", errors.New("lost private AVD")
		}
		return command(ctx, "node", script, action, lab.device, lab.avd.name, dir, apk(side), lab.Builds[side].SHA256)
	}
	stop := func() error {
		_, err := call(context.Background(), "stop")
		return err
	}
	home, err := call(ctx, "start")
	if err != nil {
		return endpoint{}, errors.Join(errors.New("start AVD receiver"), err)
	}
	if home != "D1" {
		return endpoint{}, errors.Join(errors.New("missing empty Android home"), stop())
	}
	return endpoint{androidHome: home, stop: stop, read: func() ([]counter, error) {
		data, err := call(ctx, "sample")
		var rows []counter
		if err != nil || json.Unmarshal([]byte(data), &rows) != nil {
			return nil, errors.New("AVD counter read failed")
		}
		return rows, nil
	}}, nil
}
