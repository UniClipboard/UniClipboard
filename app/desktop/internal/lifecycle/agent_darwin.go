package lifecycle

import (
	"context"
	"os"

	"github.com/uniclipboard/unic/internal/servicelaunch/macagent"
)

func startAgent(ctx context.Context, executable, dir, socket string, owner *os.File, trace bool) (int, *os.File, error) {
	session, err := macagent.Start(ctx, executable, dir, socket, owner, trace)
	if session == nil {
		return 0, nil, err
	}
	return session.PID, session.Exit, nil
}
