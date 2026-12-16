package models

import "errors"

// ErrNotFound marks a definitive "does not exist" answer (404 / empty result from an
// authoritative source, or a returned identifier that does not match the requested one).
// Any other non-nil lookup error means the lookup FAILED (network, 429, 5xx, all sources
// errored): callers must report that as "unknown", never as "not found".
var ErrNotFound = errors.New("not found")

// SourceError reports that one source failed (or could not honour a filter) during a search.
type SourceError struct {
	Source string `json:"source"`
	Error  string `json:"error"`
}
