package verify

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/hossam1522/VerifiSci/pkg/models"
	"github.com/hossam1522/VerifiSci/pkg/sources"
)

const (
	// MaxRefs is the maximum number of references allowed for positional/file/MCP verification.
	MaxRefs = 25
	// MaxBibEntries is the maximum number of entries allowed when verifying a .bib file.
	MaxBibEntries = 200
)

// PaperGetter fetches paper metadata for an already-resolved identifier and type.
type PaperGetter func(identifier, idType string) (*models.Paper, error)

// RefResult represents the verification outcome for a single reference.
type RefResult struct {
	Input        string        `json:"input"`
	ResolvedID   string        `json:"resolved_id"`
	ResolvedType string        `json:"resolved_type"`
	Found        bool          `json:"found"`
	Paper        *models.Paper `json:"paper"`
	Error        *string       `json:"error"`
}

// Report aggregates verification results across all checked references.
type Report struct {
	Total    int         `json:"total"`
	Found    int         `json:"found"`
	NotFound int         `json:"not_found"`
	Results  []RefResult `json:"results"`
}

// BibEntry represents a parsed entry from a BibTeX document.
type BibEntry struct {
	Key        string
	Type       string
	Identifier string
	Error      string
}

// VerifyRefs resolves and verifies each reference string using getter.
// It never aborts early on individual reference failures.
func VerifyRefs(refs []string, getter PaperGetter) Report {
	report := Report{
		Total:   len(refs),
		Results: make([]RefResult, 0, len(refs)),
	}

	for _, ref := range refs {
		res := verifyOne(ref, getter)
		if res.Found {
			report.Found++
		} else {
			report.NotFound++
		}
		report.Results = append(report.Results, res)
	}

	return report
}

// VerifyBibEntries verifies parsed BibTeX entries using getter.
// Entries that lacked any extractable identifier become failed RefResults without panicking.
func VerifyBibEntries(entries []BibEntry, getter PaperGetter) Report {
	report := Report{
		Total:   len(entries),
		Results: make([]RefResult, 0, len(entries)),
	}

	for _, entry := range entries {
		var res RefResult
		if entry.Error != "" || strings.TrimSpace(entry.Identifier) == "" {
			errMsg := entry.Error
			if errMsg == "" {
				errMsg = "no DOI or arXiv identifier found in BibTeX entry"
			}
			input := entry.Key
			if input == "" {
				input = "@" + entry.Type
			}
			res = RefResult{
				Input: input,
				Found: false,
				Error: &errMsg,
			}
		} else {
			res = verifyOne(entry.Identifier, getter)
		}

		if res.Found {
			report.Found++
		} else {
			report.NotFound++
		}
		report.Results = append(report.Results, res)
	}

	return report
}

func verifyOne(ref string, getter PaperGetter) RefResult {
	trimmed := strings.TrimSpace(ref)
	if trimmed == "" {
		errMsg := "empty reference"
		return RefResult{
			Input: ref,
			Found: false,
			Error: &errMsg,
		}
	}

	resolvedID, resolvedType := sources.ExtractIdentifierInfo(trimmed, "")
	if getter == nil {
		errMsg := "no paper getter configured"
		return RefResult{
			Input:        ref,
			ResolvedID:   resolvedID,
			ResolvedType: resolvedType,
			Found:        false,
			Error:        &errMsg,
		}
	}

	paper, err := getter(resolvedID, resolvedType)
	if err != nil || paper == nil {
		errMsg := "paper not found"
		if err != nil {
			errMsg = err.Error()
		}
		return RefResult{
			Input:        ref,
			ResolvedID:   resolvedID,
			ResolvedType: resolvedType,
			Found:        false,
			Paper:        nil,
			Error:        &errMsg,
		}
	}

	return RefResult{
		Input:        ref,
		ResolvedID:   resolvedID,
		ResolvedType: resolvedType,
		Found:        true,
		Paper:        paper,
		Error:        nil,
	}
}

// ParseDOIFile parses a newline-delimited list of references/DOIs,
// skipping blank lines and # comments.
func ParseDOIFile(text string) []string {
	var refs []string
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		refs = append(refs, trimmed)
	}
	return refs
}

// FormatSummary returns a compact text summary of a verification Report.
func FormatSummary(report Report) string {
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Verified %d reference(s): %d found, %d not found\n", report.Total, report.Found, report.NotFound))
	for _, r := range report.Results {
		sb.WriteString(FormatResultLine(r))
		sb.WriteByte('\n')
	}
	return strings.TrimRight(sb.String(), "\n")
}

// FormatResultLine formats a single RefResult as one human-readable line.
func FormatResultLine(r RefResult) string {
	if r.Found && r.Paper != nil {
		id := r.ResolvedID
		if id == "" {
			id = r.Input
		}
		if r.Paper.Year != "" {
			return fmt.Sprintf("FOUND %s — %s (%s)", id, r.Paper.Title, r.Paper.Year)
		}
		return fmt.Sprintf("FOUND %s — %s", id, r.Paper.Title)
	}
	errMsg := "not found"
	if r.Error != nil && *r.Error != "" {
		errMsg = *r.Error
	}
	return fmt.Sprintf("NOT FOUND %s (%s)", r.Input, errMsg)
}

// ParseBib extracts entries and their DOI/arXiv identifiers from BibTeX text.
// Entries lacking any supported identifier are returned with a non-empty Error field.
func ParseBib(text string) []BibEntry {
	var entries []BibEntry
	n := len(text)
	i := 0

	for i < n {
		// Skip whitespace and % line comments outside entries.
		if text[i] == '%' {
			for i < n && text[i] != '\n' {
				i++
			}
			continue
		}
		if text[i] != '@' {
			i++
			continue
		}

		// Read @type
		i++ // skip '@'
		typeStart := i
		for i < n && (unicode.IsLetter(rune(text[i])) || unicode.IsDigit(rune(text[i])) || text[i] == '_' || text[i] == '-') {
			i++
		}
		entryType := strings.ToLower(strings.TrimSpace(text[typeStart:i]))

		// Skip whitespace before opening delimiter
		for i < n && unicode.IsSpace(rune(text[i])) {
			i++
		}
		if i >= n || (text[i] != '{' && text[i] != '(') {
			continue
		}

		openDelim := text[i]
		closeDelim := byte('}')
		if openDelim == '(' {
			closeDelim = ')'
		}
		i++ // skip opening delimiter

		// Extract full balanced body of this @entry
		bodyStart := i
		depth := 1
		inQuote := false
		for i < n && depth > 0 {
			ch := text[i]
			if ch == '\\' && i+1 < n {
				i += 2
				continue
			}
			if ch == '"' && depth == 1 {
				inQuote = !inQuote
				i++
				continue
			}
			if !inQuote {
				if ch == openDelim {
					depth++
				} else if ch == closeDelim {
					depth--
					if depth == 0 {
						break
					}
				}
			}
			i++
		}
		body := text[bodyStart:i]
		if i < n && text[i] == closeDelim {
			i++
		}

		if entryType == "comment" || entryType == "preamble" || entryType == "string" || entryType == "" {
			continue
		}

		entries = append(entries, parseBibEntry(entryType, body))
	}

	return entries
}

func parseBibEntry(entryType, body string) BibEntry {
	entry := BibEntry{Type: entryType}

	// Find first comma separating citation key from fields (outside braces/quotes).
	commaIdx := strings.IndexByte(body, ',')
	if commaIdx == -1 {
		entry.Key = strings.TrimSpace(body)
		entry.Error = "malformed BibTeX entry: missing fields"
		return entry
	}

	entry.Key = strings.TrimSpace(body[:commaIdx])
	fields := parseBibFields(body[commaIdx+1:])

	if doi := strings.TrimSpace(fields["doi"]); doi != "" {
		entry.Identifier = doi
		return entry
	}

	if eprint := strings.TrimSpace(fields["eprint"]); eprint != "" {
		archive := strings.ToLower(strings.TrimSpace(fields["archiveprefix"]))
		if archive == "" {
			archive = strings.ToLower(strings.TrimSpace(fields["eprinttype"]))
		}
		_, resolvedType := sources.ExtractIdentifierInfo(eprint, "")
		if archive == "arxiv" || resolvedType == "ARXIV" || strings.HasPrefix(strings.ToLower(eprint), "arxiv:") {
			if !strings.HasPrefix(strings.ToLower(eprint), "arxiv:") && resolvedType != "ARXIV" {
				entry.Identifier = "arXiv:" + eprint
			} else {
				entry.Identifier = eprint
			}
			return entry
		}
	}

	if rawURL := strings.TrimSpace(fields["url"]); rawURL != "" {
		lowerURL := strings.ToLower(rawURL)
		if strings.Contains(lowerURL, "doi.org/") || strings.Contains(lowerURL, "arxiv.org/abs/") || strings.Contains(lowerURL, "arxiv.org/pdf/") {
			entry.Identifier = rawURL
			return entry
		}
	}

	if entry.Key != "" {
		entry.Error = fmt.Sprintf("no DOI or arXiv identifier found in BibTeX entry %q", entry.Key)
	} else {
		entry.Error = "no DOI or arXiv identifier found in BibTeX entry"
	}
	return entry
}

func parseBibFields(s string) map[string]string {
	fields := make(map[string]string)
	n := len(s)
	i := 0

	for i < n {
		// Skip whitespace and commas
		for i < n && (unicode.IsSpace(rune(s[i])) || s[i] == ',') {
			i++
		}
		if i >= n {
			break
		}

		// Read field name
		nameStart := i
		for i < n && (unicode.IsLetter(rune(s[i])) || unicode.IsDigit(rune(s[i])) || s[i] == '_' || s[i] == '-') {
			i++
		}
		name := strings.ToLower(strings.TrimSpace(s[nameStart:i]))

		for i < n && unicode.IsSpace(rune(s[i])) {
			i++
		}
		if i >= n || s[i] != '=' {
			// Skip to next comma if malformed field
			for i < n && s[i] != ',' {
				i++
			}
			continue
		}
		i++ // skip '='

		val, nextIdx := readBibValue(s, i)
		i = nextIdx
		if name != "" {
			fields[name] = strings.TrimSpace(val)
		}
	}

	return fields
}

func readBibValue(s string, i int) (string, int) {
	n := len(s)
	var parts []string

	for i < n {
		for i < n && unicode.IsSpace(rune(s[i])) {
			i++
		}
		if i >= n || s[i] == ',' {
			break
		}

		switch s[i] {
		case '{':
			i++
			start := i
			depth := 1
			for i < n && depth > 0 {
				if s[i] == '\\' && i+1 < n {
					i += 2
					continue
				}
				if s[i] == '{' {
					depth++
				} else if s[i] == '}' {
					depth--
					if depth == 0 {
						break
					}
				}
				i++
			}
			parts = append(parts, s[start:i])
			if i < n && s[i] == '}' {
				i++
			}
		case '"':
			i++
			start := i
			depth := 0
			for i < n {
				if s[i] == '\\' && i+1 < n {
					i += 2
					continue
				}
				if s[i] == '{' {
					depth++
				} else if s[i] == '}' && depth > 0 {
					depth--
				} else if s[i] == '"' && depth == 0 {
					break
				}
				i++
			}
			parts = append(parts, s[start:i])
			if i < n && s[i] == '"' {
				i++
			}
		default:
			start := i
			for i < n && s[i] != ',' && s[i] != '#' && !unicode.IsSpace(rune(s[i])) {
				i++
			}
			parts = append(parts, s[start:i])
		}

		for i < n && unicode.IsSpace(rune(s[i])) {
			i++
		}
		if i < n && s[i] == '#' {
			i++
			continue
		}
		break
	}

	return strings.Join(parts, ""), i
}
