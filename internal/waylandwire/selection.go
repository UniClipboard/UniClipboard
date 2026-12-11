//go:build linux || darwin

package waylandwire

import (
	"encoding/binary"
	"errors"
	"strconv"
	"sync"
	"time"
)

const (
	displayDeleteID       = 1
	selectionRegular      = 1
	selectionFinished     = 2
	selectionPrimary      = 3
	selectionDestroyOffer = 1
	selectionSyncTimeout  = 2 * time.Second
)

// Selection tracks regular clipboard changes on one data-control connection.
// Its generation is local to the tracker and is never derived from content.
type Selection struct {
	mu         sync.Mutex
	path       string
	conn       *Conn
	deviceID   uint32
	callbackID uint32
	generation uint64
	closed     bool
}

func NewSelection(path string) *Selection { return &Selection{path: path} }

func (s *Selection) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	s.disconnect()
}

// Generation returns the latest regular selection after a compositor round
// trip. A failed connection is discarded and the next call can reconnect.
func (s *Selection) Generation() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return "", errors.New("wayland: clipboard tracker closed")
	}
	if s.conn == nil {
		if err := s.connect(); err != nil {
			return "", err
		}
	}
	if err := s.syncSelection(); err != nil {
		s.disconnect()
		return "", err
	}
	return strconv.FormatUint(s.generation, 10), nil
}

func (s *Selection) connect() error {
	conn, err := Dial(s.path)
	if err != nil {
		return err
	}
	device, err := conn.bindDataDevice()
	if err != nil {
		conn.Close()
		return err
	}
	s.conn, s.deviceID, s.callbackID = conn, device, conn.AllocateID()
	s.generation++
	return nil
}

func (s *Selection) disconnect() {
	if s.conn != nil {
		s.conn.Close()
		s.conn = nil
	}
}

func (s *Selection) syncSelection() error {
	if err := s.conn.uc.SetDeadline(time.Now().Add(selectionSyncTimeout)); err != nil {
		return err
	}
	if err := s.conn.Send(DisplayID, OpSync, EncodeU32s(s.callbackID), nil); err != nil {
		return err
	}
	var eventErr error
	err := s.conn.readUntilEvent(func(id uint32, opcode uint16, payload []byte) bool {
		if id == DisplayID && opcode == displayDeleteID && len(payload) == 4 {
			return binary.LittleEndian.Uint32(payload) == s.callbackID
		}
		if id == s.deviceID {
			eventErr = s.handleSelectionEvent(opcode, payload)
		}
		return eventErr != nil
	})
	if err != nil {
		return err
	}
	return eventErr
}

func (s *Selection) handleSelectionEvent(opcode uint16, payload []byte) error {
	switch opcode {
	case selectionFinished:
		return errors.New("wayland: clipboard device no longer available")
	case selectionRegular, selectionPrimary:
		if len(payload) != 4 {
			return errors.New("wayland: invalid clipboard selection")
		}
		if opcode == selectionRegular {
			s.generation++
		}
		if offer := binary.LittleEndian.Uint32(payload); offer != 0 {
			return s.conn.Send(offer, selectionDestroyOffer, nil, nil)
		}
	}
	return nil
}
