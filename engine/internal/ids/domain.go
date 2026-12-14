package ids

// Identifiers are opaque, case-sensitive strings. Never derive anything from
// their content.
// DeviceID is stable across processes and restarts.
type Device string

type Plugin string
