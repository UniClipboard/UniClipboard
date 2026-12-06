package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"net"
	"regexp"
	"strings"
	"time"
)

type autoClient struct {
	endpoint string
	windowID int
}

type autoBounds struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

type autoNode struct {
	ID     string     `json:"id"`
	Role   string     `json:"role"`
	Label  string     `json:"label"`
	Value  string     `json:"value"`
	States []string   `json:"states"`
	Bounds autoBounds `json:"bounds"`
}

func (c *autoClient) call(ctx context.Context, method string, params, out any) error {
	deadline := 8 * time.Second
	if method == "capture" {
		deadline = 20 * time.Second
	}
	conn, err := (&net.Dialer{Timeout: 2 * time.Second}).DialContext(ctx, "unix", c.endpoint)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	if err := conn.SetDeadline(time.Now().Add(deadline)); err != nil {
		return err
	}
	if err := json.NewEncoder(conn).Encode(map[string]any{
		"id":     1,
		"method": method,
		"params": params,
	}); err != nil {
		return err
	}
	var resp struct {
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.NewDecoder(conn).Decode(&resp); err != nil {
		return err
	}
	if resp.Error != nil {
		return fmt.Errorf("automation %s: %s", resp.Error.Code, resp.Error.Message)
	}
	if out != nil {
		return json.Unmarshal(resp.Result, out)
	}
	return nil
}

func (c *autoClient) waitWindow(ctx context.Context, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		var result struct {
			Windows []struct {
				ID      int    `json:"id"`
				Kind    string `json:"kind"`
				Visible bool   `json:"visible"`
			} `json:"windows"`
		}
		if err := c.call(ctx, "windows", nil, &result); err == nil {
			for _, w := range result.Windows {
				if w.Visible && w.Kind == "content" {
					c.windowID = w.ID
					return nil
				}
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(150 * time.Millisecond):
		}
	}
	return errors.New("timed out waiting for visible content window")
}

func (c *autoClient) idle(ctx context.Context, timeoutMs int) {
	_ = c.call(ctx, "idle", map[string]any{"window": c.windowID, "timeout": timeoutMs}, nil)
}

func (c *autoClient) tree(ctx context.Context) ([]autoNode, error) {
	var out struct {
		Nodes []autoNode `json:"nodes"`
	}
	if err := c.call(ctx, "tree", map[string]any{"window": c.windowID}, &out); err != nil {
		return nil, err
	}
	return out.Nodes, nil
}

func (c *autoClient) captureImage(ctx context.Context) (image.Image, []byte, error) {
	var out struct {
		PNG string `json:"png"`
	}
	if err := c.call(ctx, "capture", map[string]any{"window": c.windowID}, &out); err != nil {
		return nil, nil, err
	}
	raw, err := base64.StdEncoding.DecodeString(out.PNG)
	if err != nil {
		return nil, nil, err
	}
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, nil, err
	}
	return img, raw, nil
}

func (c *autoClient) clickAt(ctx context.Context, x, y float64) error {
	return c.call(ctx, "input", map[string]any{
		"window": c.windowID,
		"events": []any{map[string]any{"type": "click", "x": x, "y": y}},
	}, nil)
}

func (c *autoClient) sendKey(ctx context.Context, key string) error {
	return c.call(ctx, "input", map[string]any{
		"window": c.windowID,
		"events": []any{map[string]any{"type": "key", "key": key}},
	}, nil)
}

func (c *autoClient) setValue(ctx context.Context, nodeID, text string) error {
	return c.call(ctx, "act", map[string]any{
		"window": c.windowID,
		"id":     nodeID,
		"action": "setValue",
		"text":   text,
	}, nil)
}

func (c *autoClient) scrollIntoView(ctx context.Context, nodeID string) {
	_ = c.call(ctx, "act", map[string]any{
		"window": c.windowID,
		"id":     nodeID,
		"action": "scrollIntoView",
	}, nil)
}

func hasValidBounds(n autoNode) bool {
	return n.Bounds.Width > 1 && n.Bounds.Height > 1
}

func findFirstNode(nodes []autoNode, pred func(autoNode) bool) (autoNode, bool) {
	for _, n := range nodes {
		if hasValidBounds(n) && pred(n) {
			return n, true
		}
	}
	return autoNode{}, false
}

// matchNode locates the best accessible element matching role and label (exact, ~regex, or substring fallback).
func matchNode(nodes []autoNode, role, label string) (autoNode, bool) {
	wantRole := strings.ToLower(strings.TrimSpace(role))
	roleOK := func(n autoNode) bool {
		return wantRole == "" || wantRole == "any" || wantRole == "*" || strings.EqualFold(n.Role, wantRole)
	}

	isRegex := strings.HasPrefix(label, "~")
	var re *regexp.Regexp
	if isRegex {
		re, _ = regexp.Compile("(?i)" + strings.TrimPrefix(label, "~"))
	}
	labelOK := func(n autoNode) bool {
		if isRegex {
			return re != nil && re.MatchString(n.Label)
		}
		return n.Label == label
	}

	if n, ok := findFirstNode(nodes, func(n autoNode) bool { return roleOK(n) && labelOK(n) }); ok {
		return n, true
	}
	if n, ok := findFirstNode(nodes, labelOK); ok {
		return n, true
	}
	if !isRegex && label != "" {
		needle := strings.ToLower(label)
		return findFirstNode(nodes, func(n autoNode) bool {
			return strings.Contains(strings.ToLower(n.Label), needle)
		})
	}
	return autoNode{}, false
}
