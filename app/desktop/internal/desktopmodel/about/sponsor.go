package about

import (
	"net/url"
	"strings"
)

// Sponsor matches the public website feed returned by GET /api/v1/sponsors.
type Sponsor struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	URL    string `json:"url,omitempty"`
	Since  string `json:"since,omitempty"`
	Note   string `json:"note,omitempty"`
	Avatar string `json:"avatar,omitempty"`
	Tier   string `json:"tier,omitempty"`
}

func AllowedExternalURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.User != nil || u.Host == "" {
		return false
	}
	return u.Scheme == "https" || u.Scheme == "http"
}
