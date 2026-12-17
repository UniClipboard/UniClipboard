package clipstream

import (
	"net"
	"sync/atomic"
	"time"
)

// DeadlineConn bounds a stalled framed body without timing out idle peers
// or imposing a total transfer deadline. The single wire reader owns body.
// Reads and writes use separate flags and deadlines; control writes keep their own budget.
// A bulk body may encounter longer network gaps than a small control event.
const BodyIdleTimeout = 30 * time.Second

type DeadlineConn struct {
	net.Conn
	ReadingBody bool
	WritingBody bool
	LastRxNs    *atomic.Int64
	LastTxNs    *atomic.Int64
}

func (c *DeadlineConn) Read(p []byte) (int, error) {
	if c.ReadingBody {
		if err := c.SetReadDeadline(time.Now().Add(BodyIdleTimeout)); err != nil {
			return 0, err
		}
		defer func() { _ = c.SetReadDeadline(time.Time{}) }()
	}
	n, err := c.Conn.Read(p)
	if n > 0 && c.LastRxNs != nil {
		c.LastRxNs.Store(time.Now().UnixNano())
	}
	return n, err
}

// The single framed writer owns WritingBody while holding the session writer lock.
func (c *DeadlineConn) Write(p []byte) (int, error) {
	if c.WritingBody {
		if err := c.SetWriteDeadline(time.Now().Add(BodyIdleTimeout)); err != nil {
			return 0, err
		}
		defer func() { _ = c.SetWriteDeadline(time.Time{}) }()
	}
	n, err := c.Conn.Write(p)
	if n > 0 && c.LastTxNs != nil {
		c.LastTxNs.Store(time.Now().UnixNano())
	}
	return n, err
}
