package i18n

import "testing"

func TestResolveLanguage(t *testing.T) {
	tests := []struct {
		name       string
		configured string
		preferred  []string
		want       string
	}{
		{name: "explicit configured wins", configured: "ja", preferred: []string{"en-US"}, want: "ja"},
		{name: "empty preferred falls back to zh-CN", configured: "", preferred: nil, want: "zh-CN"},
		{name: "english macOS", configured: "", preferred: []string{"en-US"}, want: "en"},
		{name: "french falls back to en", configured: "", preferred: []string{"fr-US"}, want: "en"},
		{name: "italian then japanese picks japanese", configured: "", preferred: []string{"it-US", "ja-JP"}, want: "ja"},
		{name: "simplified chinese", configured: "", preferred: []string{"zh-Hans-CN", "en-US"}, want: "zh-CN"},
		{name: "portuguese", configured: "", preferred: []string{"pt_PT"}, want: "pt-BR"},
		{name: "russian", configured: "", preferred: []string{"ru-RU"}, want: "ru"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := ResolveLanguage(tc.configured, tc.preferred); got != tc.want {
				t.Fatalf("ResolveLanguage(%q, %v) = %q, want %q", tc.configured, tc.preferred, got, tc.want)
			}
		})
	}
}
