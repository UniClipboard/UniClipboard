// Package reportui owns the Desktop support sheet shared by Settings and startup.
package reportui

import (
	"context"
	"errors"
	"slices"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/reports"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
)

type state struct {
	preview *reports.Preview
	history []reports.Record
	index   int
	confirm bool
	copied  bool
	message string
}

func (v state) current() reports.Record {
	if v.index >= 0 && v.index < len(v.history) {
		return v.history[v.index]
	}
	return reports.Record{}
}

type Panel struct {
	open       *ui.Signal[bool]
	revision   *ui.Signal[int]
	client     *reports.Client
	cancel     context.CancelFunc
	generation int
	working    bool
	view       state
}

func (p *Panel) refresh() { p.revision.Set(p.revision.Peek() + 1) }

func (p *Panel) Open(c *reports.Client) {
	if c == nil || p.open == nil || p.open.Peek() {
		return
	}
	p.client = c
	p.view = state{index: -1}
	p.open.Set(true)
	p.run(func(ctx context.Context) (state, error) {
		history, err := c.History()
		if err != nil || len(history) > 0 {
			return state{history: history}, err
		}
		preview, err := c.Preview(ctx)
		return state{index: -1, preview: preview}, err
	})
}

func (p *Panel) stop() {
	p.generation++
	if p.cancel != nil {
		p.cancel()
		p.cancel = nil
	}
	p.working = false
}

func (p *Panel) Hide() {
	if p.open != nil && p.open.Peek() {
		p.stop()
		p.open.Set(false)
	}
}

func (p *Panel) run(action func(context.Context) (state, error)) {
	if p.cancel != nil || !p.open.Peek() {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	p.cancel = cancel
	p.generation++
	generation := p.generation
	c := ui.Current()
	c.After(desktopkit.LazyLoadDelay, func() {
		if p.generation == generation && p.cancel != nil {
			p.working = true
			p.refresh()
		}
	})
	go func() {
		result, err := action(ctx)
		c.Post(func() {
			if p.generation != generation || !p.open.Peek() {
				return
			}
			p.stop()
			if err != nil {
				result.message = problem(err, result.current())
			}
			p.view = result
			p.refresh()
		})
	}()
}

func problem(err error, r reports.Record) string {
	switch {
	case errors.Is(err, reports.ErrProxy):
		return "无法读取网络代理设置。请检查配置文件。"
	case errors.Is(err, reports.ErrStorage):
		return "无法在本机保存或读取报告编号。请检查数据目录。"
	case errors.Is(err, reports.ErrDenied):
		return "服务拒绝了请求，请检查访问权限。"
	case errors.Is(err, reports.ErrLimited):
		return "请求过于频繁，请稍后重试。"
	case r.Deleting:
		return "请重试删除。确认前，支持团队可能仍能查看报告。"
	case errors.Is(err, reports.ErrMissing):
		return "还没收到报告编号，请稍后再检查。"
	case errors.Is(err, reports.ErrExpired):
		return "预览已过期，请重新生成。"
	case errors.Is(err, reports.ErrRejected):
		return "报告未被接受。请检查系统时间或导出本地日志。"
	case errors.Is(err, reports.ErrUnconfirmed):
		return "报告可能已经上传。请先检查状态，避免重复发送。"
	case errors.Is(err, reports.ErrEmpty):
		return "最近 24 小时内没有可分享的诊断记录。"
	default:
		return "无法读取诊断日志，请重试。"
	}
}

func (p *Panel) prepare() {
	c, v := p.client, p.view
	p.run(func(ctx context.Context) (state, error) {
		preview, err := c.Preview(ctx)
		return state{preview: preview, history: v.history, index: -1}, err
	})
}

func (p *Panel) submit() {
	c, v := p.client, p.view
	p.run(func(ctx context.Context) (state, error) {
		r, err := c.Upload(ctx, v.preview)
		if r.CreatedAt.IsZero() {
			return state{history: v.history, index: -1}, err
		}
		return state{history: append([]reports.Record{r}, v.history...)}, err
	})
}

func (p *Panel) change(action func(context.Context, reports.Record) (reports.Record, error)) {
	v := p.view
	p.run(func(ctx context.Context) (state, error) {
		r, err := action(ctx, v.current())
		history := append([]reports.Record(nil), v.history...)
		next := state{history: history, index: v.index}
		if err == nil && r.CreatedAt.IsZero() {
			next.history = slices.Delete(history, v.index, v.index+1)
			next.index = -1
			next.message = "报告已删除"
		} else {
			history[v.index] = r
		}
		return next, err
	})
}
