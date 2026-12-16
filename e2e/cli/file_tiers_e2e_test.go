package e2e

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"github.com/rogpeppe/go-internal/testscript"

	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
)

func cmdAuditFileBlocked(ts *testscript.TestScript, _ bool, args []string) {
	if len(args) != 2 {
		ts.Fatalf("usage: audit-file-blocked node count")
	}
	want, err := strconv.Atoi(args[1])
	ts.Check(err)
	n := stateOf(ts).node(ts, args[0])
	client := api.NewClient(n.sock)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for ctx.Err() == nil {
		page, err := client.ListAuditTraces(ctx, engineapi.AuditListQuery{ReasonCode: "large_file_auto_sync_blocked"})
		ts.Check(err)
		if len(page.Traces) >= want {
			for _, trace := range page.Traces {
				if trace.HistoryID == "" {
					ts.Fatalf("blocked copy has no persisted history reference")
				}
				detail, err := client.GetAuditTrace(ctx, trace.TraceID)
				ts.Check(err)
				ts.Check(json.NewEncoder(ts.Stdout()).Encode(detail))
			}
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	ts.Fatalf("expected %d blocked file traces", want)
}
