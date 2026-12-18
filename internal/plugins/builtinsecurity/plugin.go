//go:build !unic_client

package builtinsecurity

import (
	"context"
	"errors"
	"time"

	"github.com/uniclipboard/unic/plugin"
)

// Plugin is the in-process Sensitive Content Guard processor.
type Plugin struct {
	host     plugin.Host
	settings Settings
	detector *Detector
}

// New validates settings and constructs the built-in security guard plugin.
func New(s Settings) (*Plugin, error) {
	if err := s.Validate(); err != nil {
		return nil, err
	}
	norm := s.Normalized()
	det, err := newDetector(norm.detectorOptions())
	if err != nil {
		return nil, err
	}
	return &Plugin{
		settings: norm,
		detector: det,
	}, nil
}

// Spec declares builtin.security as a Guard-stage processor.
func (*Plugin) Spec() plugin.Spec {
	return plugin.Spec{
		ID:             ID,
		Version:        "1.0.0",
		APIVersion:     1,
		Capabilities:   []string{plugin.CapProcessor},
		ProcessorStage: plugin.ProcessorStageGuard,
	}
}

func (p *Plugin) Init(_ context.Context, host plugin.Host, cfg plugin.Config) error {
	if len(cfg) != 0 {
		return errors.New("builtin.security takes no raw config map")
	}
	p.host = host
	return nil
}

func (*Plugin) Start(context.Context) error { return nil }

func (p *Plugin) Close(context.Context) error {
	p.host = nil
	return nil
}

// Process inspects each captured or received clipboard item and applies the
// configured interception policy when sensitive content is detected.
func (p *Plugin) Process(ctx context.Context, c plugin.ProcessContext) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if p.detector == nil {
		return nil
	}
	if c.Event() == plugin.EventReceived && !p.settings.InterceptReceivedEnabled() {
		return nil
	}

	match, sensitive, err := p.detector.Evaluate(ctx, c.Item())
	if err != nil {
		return err
	}
	if !sensitive {
		return nil
	}
	if ar, ok := c.(interface{ SetAuditReason(string) }); ok {
		ar.SetAuditReason(string(match.Category))
	}

	switch p.settings.EffectiveMode() {
	case ModeBlock:
		if err := c.SetPersist(false); err != nil {
			return err
		}
		if err := c.SetSync(false); err != nil {
			return err
		}
	case ModeBlockSync:
		if err := c.SetSync(false); err != nil {
			return err
		}
		if err := c.AddTag(p.settings.EffectiveTag()); err != nil {
			return err
		}
	case ModeExpire:
		if err := c.SetSync(false); err != nil {
			return err
		}
		if err := c.AddTag(p.settings.EffectiveTag()); err != nil {
			return err
		}
		if err := c.SetExpire(time.Duration(p.settings.EffectiveExpireSeconds()) * time.Second); err != nil {
			return err
		}
	default:
		return plugin.ErrInvalidConfig
	}

	if p.settings.NotifyEnabled() && p.host != nil {
		p.host.Notify(ctx, notificationText(p.settings.EffectiveMode(), match.Category))
	}
	return nil
}

// notificationText formats a bounded, content-free user notification naming
// only the generic interception mode and rule category.
func notificationText(mode string, category Category) string {
	label := categoryLabel(category)
	switch mode {
	case ModeBlock:
		return "Blocked sensitive content (" + label + "): not saved to history or synced."
	case ModeBlockSync:
		return "Protected sensitive content (" + label + "): sync disabled."
	case ModeExpire:
		return "Protected sensitive content (" + label + "): local-only with auto-expiry."
	default:
		return "Protected sensitive content (" + label + ")."
	}
}

func categoryLabel(category Category) string {
	switch category {
	case CategoryPasswordManager:
		return "password manager"
	case CategoryBlockedApp:
		return "blocked app"
	case CategoryPrivateKey:
		return "private key"
	case CategoryToken:
		return "API token"
	case CategoryConnectionString:
		return "connection string"
	case CategoryCredential:
		return "credential"
	case CategorySensitiveFile:
		return "sensitive file"
	case CategoryCustomPattern:
		return "custom rule"
	case CategoryCustomKeyword:
		return "custom keyword"
	default:
		return "sensitive data"
	}
}
