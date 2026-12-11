package engine

import (
	"errors"
	"testing"
)

func TestReplaceExternalPluginsPublishesBackendAfterCommit(t *testing.T) {
	const id = "example.replace"
	original := chanInstanceID(id)
	n := newContentNode(t, func(o *Options) { o.Plugins = []PluginInstance{original} })
	start(t, n)

	before := n.e.channelBackend(id)
	if before == nil {
		t.Fatal("backend was not registered at startup")
	}
	replacement := chanInstanceID(id)
	replacement.Process.Env = append(replacement.Process.Env, "UNIC_TEST_LEAVE=fail")

	commitErr := errors.New("failed to persist installation")
	if err := n.e.ReplaceExternalPlugins(bg, []PluginInstance{replacement}, func() error {
		if current := n.e.channelBackend(id); current != before {
			t.Error("backend was published before commit")
		}
		return commitErr
	}); !errors.Is(err, commitErr) {
		t.Fatalf("replace with rejected commit: %v", err)
	}
	restored := n.e.channelBackend(id)
	if restored == nil || restored == before || restored.preparing.Load() {
		t.Fatal("previous backend was not restarted and published")
	}
	channel := addCh(t, n, id)
	if err := n.e.RemoveChannel(bg, RemoveChannelRequest{ID: channel.ID, ExpectedRevision: channel.Revision}); err != nil {
		t.Fatalf("restored backend could not revoke its channel: %v", err)
	}

	if err := n.e.ReplaceExternalPlugins(bg, []PluginInstance{replacement}, func() error {
		if current := n.e.channelBackend(id); current != restored {
			t.Error("backend was published before commit")
		}
		return nil
	}); err != nil {
		t.Fatalf("replace with successful commit: %v", err)
	}
	published := n.e.channelBackend(id)
	if published == nil || published == restored || published.preparing.Load() {
		t.Fatal("replacement backend was not published")
	}
	channel = addCh(t, n, id)
	if err := n.e.RemoveChannel(bg, RemoveChannelRequest{ID: channel.ID, ExpectedRevision: channel.Revision}); err == nil {
		t.Fatal("expected channel revocation to fail through the replacement backend")
	}
	kept, err := n.e.GetChannel(bg, channel.ID)
	if err != nil || kept.LastError != "remove_failed" {
		t.Fatalf("failed revocation did not preserve the channel: %+v, %v", kept, err)
	}
}
