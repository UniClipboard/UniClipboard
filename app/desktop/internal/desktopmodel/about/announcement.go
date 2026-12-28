package about

// Announcement is one public release announcement from FlareRelease.
type Announcement struct {
	ID                     string  `json:"id"`
	Severity               string  `json:"severity"`
	Title                  string  `json:"title"`
	Content                string  `json:"content"`
	ActionURL              string  `json:"actionUrl,omitempty"`
	RequireAcknowledgement bool    `json:"requireAcknowledgement"`
	PublishedAt            string  `json:"publishedAt"`
	EndsAt                 *string `json:"endsAt"`
}
