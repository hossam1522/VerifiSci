package sources

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// MaxSearchLimit is the largest accepted search result limit (CLI and MCP).
const MaxSearchLimit = 50

var yearRe = regexp.MustCompile(`^\d{4}$`)

// ValidateSearchParams checks user-facing search parameters shared by the CLI and MCP
// server: limit 1..MaxSearchLimit, 4-digit years with from <= to, known sort order.
func ValidateSearchParams(limit int, yearFrom, yearTo, sortOrder string) error {
	if limit < 1 || limit > MaxSearchLimit {
		return fmt.Errorf("limit must be between 1 and %d (got %d)", MaxSearchLimit, limit)
	}
	for _, y := range []string{yearFrom, yearTo} {
		if y != "" && !yearRe.MatchString(y) {
			return fmt.Errorf("invalid year %q: want 4 digits (YYYY)", y)
		}
	}
	if yearFrom != "" && yearTo != "" && yearFrom > yearTo {
		return fmt.Errorf("start year %s is after end year %s", yearFrom, yearTo)
	}
	if !slices.Contains(KnownSortOrders, sortOrder) {
		return fmt.Errorf("unknown sort %q (known: %s)", sortOrder, strings.Join(KnownSortOrders, ", "))
	}
	return nil
}

// ResolveSources validates a source name (case-insensitive) and expands "all" to the
// default sources plus semantic when a Semantic Scholar key is configured.
func ResolveSources(source string, hasSemanticKey bool) ([]string, error) {
	s := strings.ToLower(strings.TrimSpace(source))
	if s == "all" {
		out := slices.Clone(defaultSources)
		if hasSemanticKey {
			out = append(out, "semantic")
		}
		return out, nil
	}
	if !slices.Contains(KnownSources, s) {
		return nil, fmt.Errorf("unknown source %q (known: %s, all)", source, strings.Join(KnownSources, ", "))
	}
	return []string{s}, nil
}

// NormalizeIDType upper-cases an identifier type ("" means DOI) and checks it is one of
// SupportedIDTypes.
func NormalizeIDType(t string) (string, error) {
	u := strings.ToUpper(strings.TrimSpace(t))
	if u == "" {
		return "DOI", nil
	}
	if !slices.Contains(SupportedIDTypes, u) {
		return "", fmt.Errorf("unsupported identifier type %q (supported: %s)", t, strings.Join(SupportedIDTypes, ", "))
	}
	return u, nil
}
