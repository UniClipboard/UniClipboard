package drophost

import (
	"context"
	"time"

	"github.com/egoist/mygo/transfer"

	model "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/drop"
	"github.com/uniclipboard/unic/app/desktop/internal/dropui"
	"github.com/uniclipboard/unic/internal/clip"
)

// A window owns exactly one observation context. Closing it never calls
// CancelSubmission. Only the service can decide admission and actual route.
type session struct {
	model.State
	ctx       context.Context
	backend   dropRuntime
	post      func(func())
	update    func()
	dismiss   func(time.Duration)
	delayBusy func()
}

func (s *session) actions(closeWindow func()) dropui.Actions {
	return dropui.Actions{
		Close: closeWindow,
		Page: func(page int) {
			if s.ctx.Err() == nil && !s.Busy && page >= 0 && page*dropui.PerPage < len(s.Peers) {
				s.Page = page
				s.update()
			}
		},
		Drop: func(id string, d transfer.Drop) { s.receive(id, d, "") },
		Retry: func() {
			if s.Result.Retry != "" {
				s.receive(s.Result.ID, transfer.Drop{}, s.Result.Retry)
			}
		},
	}
}

func (s *session) load() {
	call, cancel := context.WithTimeout(s.ctx, 5*time.Second)
	defer cancel()
	peers, err := s.backend.devices(call)
	s.post(func() {
		if s.ctx.Err() != nil {
			return
		}
		s.Peers = peers
		switch {
		case err != nil:
			s.Result.Message = "无法读取设备"
		case len(peers) == 0:
			s.Result.Message = "暂无已配对设备"
		default:
			s.Result.Message = "拖到设备头像上松开发送"
		}
		s.update()
	})
}

func (s *session) receive(id string, drop transfer.Drop, history string) {
	if s.Busy || s.ctx.Err() != nil || id == "" {
		return
	}
	if s.dismiss != nil {
		s.dismiss(0)
	}
	s.Busy = true
	s.Retrying = history != ""
	if s.delayBusy != nil {
		s.delayBusy()
	}
	s.Result = model.Feedback{ID: id, Message: "正在准备"}
	s.update()
	go s.send(id, drop, history)
}

func (s *session) send(id string, drop transfer.Drop, history string) {
	var snap clip.Snapshot
	var err error
	if history == "" {
		snap, err = snapshot(s.ctx, drop)
		if err != nil {
			s.publish(model.Feedback{ID: id, Message: "无法读取拖放内容"}, true)
			return
		}
	}

	f := s.backend.send(s.ctx, id, snap, history, func(f model.Feedback) { s.publish(f, false) })
	s.publish(f, true)
}

func (s *session) publish(f model.Feedback, done bool) {
	s.post(func() {
		if s.ctx.Err() != nil {
			return
		}
		if done {
			s.ShowBusy = false
			s.Retrying = false
			if s.dismiss != nil {
				s.dismiss(0)
			}
		}
		s.Busy = !done
		s.Result = f
		s.update()
		if done && s.dismiss != nil && f.Complete() {
			s.dismiss(1500 * time.Millisecond)
		}
	})
}
