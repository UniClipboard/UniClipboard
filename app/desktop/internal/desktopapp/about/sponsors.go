package about

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/uniclipboard/unic/internal/releaseinfo"
)

const (
	defaultSponsorsAPIURL = "https://www.uniclipboard.app/api/v1/sponsors"
	sponsorsFetchTimeout  = 8 * time.Second
	maxSponsorsBodyBytes  = 1 << 20
	maxSponsorAvatarBytes = 2 << 20
	maxSponsorsCount      = 64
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

type sponsorsResponse struct {
	Items []Sponsor `json:"items"`
	Count int       `json:"count"`
}

func allowedSponsorURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.User != nil {
		return false
	}
	if u.Scheme == "https" && u.Host != "" {
		return true
	}
	if u.Scheme == "http" {
		host := u.Hostname()
		return host == "127.0.0.1" || host == "::1" || host == "localhost"
	}
	return false
}

func AllowedExternalURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.User != nil || u.Host == "" {
		return false
	}
	return u.Scheme == "https" || u.Scheme == "http"
}

func sponsorHTTPClient() *http.Client {
	return &http.Client{
		Timeout: sponsorsFetchTimeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) > 5 || !allowedSponsorURL(req.URL.String()) {
				return errors.New("unsafe redirect")
			}
			return nil
		},
	}
}

func fetchSponsorsHTTP(ctx context.Context) ([]Sponsor, error) {
	endpoint := strings.TrimSpace(os.Getenv("UNIC_SPONSORS_API_URL"))
	if endpoint == "" {
		endpoint = defaultSponsorsAPIURL
	}
	if !allowedSponsorURL(endpoint) {
		return nil, errors.New("invalid sponsors endpoint")
	}
	reqCtx, cancel := context.WithTimeout(ctx, sponsorsFetchTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, endpoint, http.NoBody)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "UniClipboard/"+releaseinfo.Version)
	resp, err := sponsorHTTPClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("sponsors fetch failed: %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxSponsorsBodyBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxSponsorsBodyBytes {
		return nil, errors.New("sponsors response exceeds limit")
	}
	return ParseSponsorsJSON(data)
}

func ParseSponsorsJSON(data []byte) ([]Sponsor, error) {
	var payload sponsorsResponse
	if err := json.Unmarshal(data, &payload); err != nil {
		return nil, err
	}
	out := make([]Sponsor, 0, min(len(payload.Items), maxSponsorsCount))
	for i, item := range payload.Items {
		if len(out) >= maxSponsorsCount {
			break
		}
		item.Name = strings.TrimSpace(item.Name)
		if item.Name == "" {
			continue
		}
		if item.ID == "" {
			item.ID = fmt.Sprintf("sponsor-%d", i)
		}
		out = append(out, item)
	}
	return out, nil
}

func fetchSponsorAvatarHTTP(ctx context.Context, rawURL string) ([]byte, error) {
	if !allowedSponsorURL(rawURL) {
		return nil, errors.New("invalid avatar URL")
	}
	reqCtx, cancel := context.WithTimeout(ctx, sponsorsFetchTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, rawURL, http.NoBody)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "UniClipboard/"+releaseinfo.Version)
	resp, err := sponsorHTTPClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("avatar fetch failed: %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxSponsorAvatarBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) == 0 || len(data) > maxSponsorAvatarBytes {
		return nil, errors.New("avatar exceeds size limit")
	}
	return data, nil
}

// Sponsors loads only while About is visible. Leaving the page cancels
// pending requests. Completed list and avatar receipts remain per window.
type Sponsors struct {
	Fetch       func(context.Context) ([]Sponsor, error)
	FetchAvatar func(context.Context, string) ([]byte, error)
	Loaded      bool
	Items       []Sponsor
	done        map[string]bool
	cancel      context.CancelFunc
}

func (s *Sponsors) Hide() {
	if s.cancel != nil {
		s.cancel()
		s.cancel = nil
		for id, done := range s.done {
			if !done {
				delete(s.done, id)
			}
		}
	}
}

func (s *Sponsors) Show(parent context.Context, post func(func()), decode func(string, []byte) func()) {
	if s.cancel != nil || parent.Err() != nil {
		return
	}
	ctx, cancel := context.WithCancel(parent)
	s.cancel = cancel
	if s.Loaded {
		s.avatars(ctx, post, decode)
		return
	}
	fetch := s.Fetch
	if fetch == nil {
		fetch = fetchSponsorsHTTP
	}
	go func() {
		items, err := fetch(ctx)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			items = nil
		}
		post(func() {
			if ctx.Err() != nil {
				return
			}
			s.Loaded, s.Items = true, items
			s.avatars(ctx, post, decode)
		})
	}()
}

func (s *Sponsors) avatars(ctx context.Context, post func(func()), decode func(string, []byte) func()) {
	fetch := s.FetchAvatar
	if fetch == nil {
		fetch = fetchSponsorAvatarHTTP
	}
	if s.done == nil {
		s.done = map[string]bool{}
	}
	for _, item := range s.Items {
		avatarURL, id := strings.TrimSpace(item.Avatar), item.ID
		if _, seen := s.done[id]; seen || avatarURL == "" || !allowedSponsorURL(avatarURL) {
			continue
		}
		s.done[id] = false
		go func() {
			raw, err := fetch(ctx, avatarURL)
			if ctx.Err() != nil {
				return
			}
			var install func()
			if err == nil && len(raw) > 0 {
				install = decode(id, raw)
			}
			post(func() {
				if ctx.Err() != nil {
					return
				}
				s.done[id] = true
				if install != nil {
					install()
				}
			})
		}()
	}
}
