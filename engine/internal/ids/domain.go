package ids

// Identifiers are opaque, case-sensitive strings. Never derive anything from
// their content.
// Device is stable across processes and restarts.
type Device string

type Plugin string

// Operation names an asynchronous operation of one instance.
type Operation string

// Request is chosen by the caller to make a request idempotent.
type Request string

// History names one persisted history record.
type History string

// Item names one processed item inside this Engine instance.
type Item string

// Receipt names an entry of the received list.
type Receipt string
