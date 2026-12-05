package config

import "testing"

func TestExternalAPIValidate(t *testing.T) {
	valid := []string{
		"127.0.0.1:17420",
		"127.0.0.1:1",
		"127.0.0.1:65535",
		"localhost:18080",
		"[::1]:17420",
		"0.0.0.0:17420",
		"0.0.0.0:8080",
	}
	for _, listen := range valid {
		if err := (ExternalAPI{Listen: listen}).validate(); err != nil {
			t.Errorf("validate(%q) = %v, want nil", listen, err)
		}
	}

	invalid := []string{
		"",
		"127.0.0.1",
		"0.0.0.0",
		"192.168.1.10:17420",
		"example.com:17420",
		"0.0.0.0:0",
		"0.0.0.0:65536",
		"0.0.0.0:08080",
		"0.0.0.0:abc",
	}
	for _, listen := range invalid {
		if err := (ExternalAPI{Listen: listen}).validate(); err == nil {
			t.Errorf("validate(%q) = nil, want error", listen)
		}
	}
}
