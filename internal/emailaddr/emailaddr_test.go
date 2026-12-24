package emailaddr

import "testing"

func TestFirst(test *testing.T) {
	for _, sample := range []struct {
		name string
		text string
		want string
	}{
		{"image name", "xxx@22.PNG", ""},
		{"other files", "logo@2x.svg, scan@3.PdF.", ""},
		{"unknown suffix", "name@team.example.unknownsuffix", ""},
		{"numeric domain", "copy demo@163.COM.", "demo@163.COM"},
		{"first valid address", "icon@2x.png <A.B+tag@Mail.Example.co.uk> next@example.com", "A.B+tag@Mail.Example.co.uk"},
		{"private suffix", "user@team.github.io", "user@team.github.io"},
		{"image label", "info@png.photography", "info@png.photography"},
	} {
		test.Run(sample.name, func(test *testing.T) {
			if got := First(sample.text, true); got != sample.want {
				test.Fatalf("First() = %q, want %q", got, sample.want)
			}
		})
	}
}
