package builtinopenurl

import (
	"strings"
	"testing"
)

func TestExtractFirstURL(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
		ok   bool
	}{
		{
			name: "plain https",
			in:   "https://example.com/path?a=1&b=2#frag",
			want: "https://example.com/path?a=1&b=2#frag",
			ok:   true,
		},
		{
			name: "multiple urls picks first",
			in:   "check https://first.example.com and https://second.example.com",
			want: "https://first.example.com",
			ok:   true,
		},
		{
			name: "trailing punctuation trimmed",
			in:   "See https://example.com/docs.",
			want: "https://example.com/docs",
			ok:   true,
		},
		{
			name: "chinese punctuation trimmed",
			in:   "打开这个链接：https://example.com/a/b，谢谢！",
			want: "https://example.com/a/b",
			ok:   true,
		},
		{
			name: "unbalanced parens trimmed",
			in:   "(see https://example.com/foo)",
			want: "https://example.com/foo",
			ok:   true,
		},
		{
			name: "balanced parens preserved",
			in:   "wiki: https://en.wikipedia.org/wiki/Go_(programming_language).",
			want: "https://en.wikipedia.org/wiki/Go_(programming_language)",
			ok:   true,
		},
		{
			name: "non-http schemes ignored",
			in:   "javascript:alert(1) file:///etc/passwd ftp://example.com/a",
			want: "",
			ok:   false,
		},
		{
			name: "empty text",
			in:   "",
			want: "",
			ok:   false,
		},
		{
			name: "hostless http ignored",
			in:   "http:// just words",
			want: "",
			ok:   false,
		},
		{
			name: "url beyond 64KiB ignored",
			in:   strings.Repeat("a", scanLimit+10) + " https://late.example.com",
			want: "",
			ok:   false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := ExtractFirstURL(tc.in)
			if ok != tc.ok || got != tc.want {
				t.Fatalf("ExtractFirstURL() = (%q, %v), want (%q, %v)", got, ok, tc.want, tc.ok)
			}
		})
	}
}
