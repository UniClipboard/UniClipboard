package e2eproof

import (
	"slices"
	"strings"
	"testing"
)

func AssertAbsentTexts(t *testing.T, texts string, forbidden ...string) {
	t.Helper()
	for _, bad := range forbidden {
		if strings.Contains(texts, bad) {
			t.Fatalf("unexpected text %q rendered in UI: %s", bad, texts)
		}
	}
}

func AssertNoAccessKeyRow(t *testing.T, nodeTexts []string) {
	t.Helper()
	if slices.Contains(nodeTexts, "接入密钥") {
		t.Fatalf("unexpected access-key row rendered in UI: %v", nodeTexts)
	}
	AssertAbsentTexts(t, strings.Join(nodeTexts, " | "),
		"填写密钥", "更换", "清除", "重新获取密钥", "一键开启", "用于自建中转服务鉴权（仅写入不回显）。",
	)
}

func AssertPresentTexts(t *testing.T, texts string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(texts, want) {
			t.Fatalf("expected %q in UI, got: %s", want, texts)
		}
	}
}
