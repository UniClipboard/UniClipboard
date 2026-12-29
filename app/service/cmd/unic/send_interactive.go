package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	api "github.com/uniclipboard/unic/internal/localapi"
)

func chooseSendInput(ctx context.Context, c *api.Client, opts sendOptions) ([]string, error) {
	var pos []string
	var history bool
	err := withSendPrompt(func(p *sendPrompt) error {
		kind := "text"
		if *opts.files {
			kind = "file"
		} else if !*opts.forceText {
			picked, err := p.choose("What would you like to send?", []sendChoice{
				{label: "Text", value: "text"},
				{label: "Files or folders", value: "file"},
				{label: "Clipboard history", value: "history"},
			}, false)
			if err != nil {
				return err
			}
			kind = picked[0]
		}
		switch kind {
		case "history":
			history = true
		case "file":
			*opts.files = true
			path, err := p.line("File or folder path", true)
			if err != nil {
				return err
			}
			pos = []string{path}
		default:
			*opts.forceText = true
			text, err := p.line("Text to send", false)
			if err != nil {
				return err
			}
			pos = []string{text}
		}
		return nil
	})
	if err != nil || !history {
		return pos, err
	}
	return nil, chooseSendHistory(ctx, c, opts)
}

// Restore terminal signal handling while the service request is in flight.
func chooseSendHistory(ctx context.Context, c *api.Client, opts sendOptions) error {
	stop := newProgressLine(errTTY, "Loading history...").Animate()
	page, err := c.QueryHistory(ctx, api.HistoryQuery{Limit: 50})
	stop()
	if err != nil {
		return err
	}
	if len(page.Items) == 0 {
		return errors.New("clipboard history is empty")
	}
	var choices []sendChoice
	for _, it := range page.Items {
		label := fmt.Sprintf("%s   %-10s %s", time.UnixMilli(it.OccurredAt()).Format("Jan 02 15:04:05"), it.Kind, humanBytes(it.TotalBytes))
		choices = append(choices, sendChoice{label: label, value: it.ID})
	}
	return withSendPrompt(func(p *sendPrompt) error {
		picked, err := p.choose("Recent clipboard history", choices, false)
		if err != nil {
			return err
		}
		*opts.resend = picked[0]
		return nil
	})
}

func sendDestinations(peers []api.PeerStatus, items []api.HistoryItem, allowCode bool) []sendChoice {
	recent := make(map[string]int64)
	for _, it := range items {
		for _, t := range it.SyncTargets {
			if t.TargetKind == "device" && t.State == "sent" {
				id := t.PeerID
				if id == "" {
					id = t.TargetID
				}
				recent[id] = max(recent[id], t.UpdatedAt)
			}
		}
	}
	names := map[string]int{}
	for _, peer := range peers {
		if peer.Kind == "" {
			names[peer.Name]++
		}
	}
	var choices []sendChoice
	for _, peer := range peers {
		if peer.Kind != "" {
			continue
		}
		label := peer.Name
		if label == "" {
			label = "Unnamed device"
		}
		if peer.Name == "" || names[peer.Name] > 1 {
			label += "  " + peer.ID[:min(8, len(peer.ID))]
		}
		name := label
		if peer.Connected {
			label += "   Online"
		} else {
			label += "   Offline"
		}
		choices = append(choices, sendChoice{label: label, value: peer.ID, device: true, search: name})
	}
	slices.SortStableFunc(choices, func(a, b sendChoice) int {
		return cmp.Compare(recent[b.value], recent[a.value])
	})
	if len(choices) > 0 {
		choices = append(choices, sendChoice{label: "All devices", value: "all"})
	}
	if allowCode {
		choices = append(choices, sendChoice{label: "Create a transfer code", value: ""})
	}
	return choices
}

func chooseSendTargets(ctx context.Context, c *api.Client, allowCode bool) (stringSliceFlag, error) {
	stop := newProgressLine(errTTY, "Loading devices...").Animate()
	st, err := c.Status(ctx)
	if err != nil {
		stop()
		return nil, err
	}
	var page api.HistoryPage
	if len(st.Peers) > 1 {
		// Ranking is optional. A failed lookup must not prevent a manual choice.
		page, _ = c.QueryHistory(ctx, api.HistoryQuery{Limit: 50})
	}
	stop()
	choices := sendDestinations(st.Peers, page.Items, allowCode)
	if len(choices) == 0 {
		return nil, errors.New("this content needs a paired device; run unic device add first")
	}
	var picked []string
	err = withSendPrompt(func(p *sendPrompt) error {
		var err error
		picked, err = p.choose("Send to", choices, true)
		return err
	})
	if err != nil {
		return nil, err
	}
	if len(picked) == 1 && picked[0] == "" {
		return nil, nil
	}
	return picked, nil
}
