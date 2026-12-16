package verify

import (
	"errors"
	"fmt"
	"regexp"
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

// Status values for RefResult.Status.
const (
	StatusFound    = "found"
	StatusNotFound = "not_found"
	StatusMismatch = "mismatch"
	StatusUnknown  = "unknown"
	StatusInvalid  = "invalid"
)

// FieldMismatch describes one metadata field that differs from the source record.
type FieldMismatch struct {
	Field    string `json:"field"`
	Expected string `json:"expected"`
	Got      string `json:"got"`
}

// RefResult represents the verification outcome for a single reference.
// Status is one of found, not_found, mismatch, unknown (lookup failed; Error holds the
// cause) or invalid (unparseable input). Found is true only for status "found".
type RefResult struct {
	Input        string          `json:"input"`
	ResolvedID   string          `json:"resolved_id"`
	ResolvedType string          `json:"resolved_type"`
	Found        bool            `json:"found"`
	Paper        *models.Paper   `json:"paper"`
	Error        *string         `json:"error"`
	Status       string          `json:"status"`
	Mismatches   []FieldMismatch `json:"mismatches,omitempty"`
}

// Report aggregates verification results across all checked references.
// Total == Found + NotFound + Mismatch + Unknown + Invalid; each count is exclusive
// (NotFound counts only definitive "does not exist" answers).
type Report struct {
	Total    int         `json:"total"`
	Found    int         `json:"found"`
	NotFound int         `json:"not_found"`
	Unknown  int         `json:"unknown"`
	Mismatch int         `json:"mismatch"`
	Invalid  int         `json:"invalid"`
	Results  []RefResult `json:"results"`
	// Warnings carries non-fatal parse cross-check notes (additive; omitted when empty).
	Warnings []string `json:"warnings,omitempty"`
}

// BibEntry represents a parsed entry from a BibTeX document.
type BibEntry struct {
	Key        string
	Type       string
	Identifier string
	Error      string
	// ParseError is set when the entry itself is structurally broken (unterminated, ...).
	ParseError string
	// Raw (LaTeX-bearing) metadata fields, empty when absent.
	Title  string
	Author string
	Year   string
}

// Options tunes VerifyRefsWithOptions.
type Options struct {
	// CheckMetadata makes positional refs accept "id|title|year|first author".
	CheckMetadata bool
}

// ExitCode maps a report to a CI exit code: 1 if any result is not_found, mismatch or
// invalid (a definite failure beats an inconclusive one); else 2 if any is unknown
// (lookup failed, nothing proven); else 0.
func ExitCode(r Report) int {
	if r.NotFound+r.Mismatch+r.Invalid > 0 || r.Total > r.Found+r.Unknown {
		return 1
	}
	if r.Unknown > 0 {
		return 2
	}
	return 0
}

func (r *Report) add(res RefResult) {
	switch res.Status {
	case StatusFound:
		r.Found++
	case StatusMismatch:
		r.Mismatch++
	case StatusUnknown:
		r.Unknown++
	case StatusInvalid:
		r.Invalid++
	default:
		r.NotFound++
	}
	r.Results = append(r.Results, res)
}

// VerifyRefs resolves and verifies each reference string using getter (existence only).
// It never aborts early on individual reference failures.
func VerifyRefs(refs []string, getter PaperGetter) Report {
	return VerifyRefsWithOptions(refs, getter, Options{})
}

// VerifyRefsWithOptions is VerifyRefs plus options. Without CheckMetadata positional refs
// are existence-only and used verbatim. With it, a ref may be
// "id|title|year|first author" (all but id optional, empty parts skipped), and any
// supplied field that disagrees with the record yields status "mismatch".
func VerifyRefsWithOptions(refs []string, getter PaperGetter, opts Options) Report {
	report := Report{Total: len(refs), Results: make([]RefResult, 0, len(refs))}
	for _, ref := range refs {
		id, exp := ref, (*Expected)(nil)
		if opts.CheckMetadata {
			id, exp = splitRef(ref)
		}
		res := verifyOne(id, getter, exp)
		res.Input = ref
		report.add(res)
	}
	return report
}

func splitRef(ref string) (string, *Expected) {
	parts := strings.Split(ref, "|")
	get := func(i int) string {
		if i < len(parts) {
			return strings.TrimSpace(parts[i])
		}
		return ""
	}
	e := &Expected{Title: get(1), Year: get(2)}
	if a := get(3); a != "" {
		e.Authors = []string{a}
	}
	return get(0), e
}

// VerifyBibEntries verifies parsed BibTeX entries using getter. Metadata present in an
// entry (title, first author, year) is always checked against the record.
// Broken or identifier-less entries become "invalid" results without panicking.
func VerifyBibEntries(entries []BibEntry, getter PaperGetter) Report {
	report := Report{Total: len(entries), Results: make([]RefResult, 0, len(entries))}
	for _, entry := range entries {
		var res RefResult
		if entry.ParseError != "" || entry.Error != "" || strings.TrimSpace(entry.Identifier) == "" {
			errMsg := entry.ParseError
			if errMsg == "" {
				errMsg = entry.Error
			}
			if errMsg == "" {
				errMsg = "no DOI or arXiv identifier found in BibTeX entry"
			}
			input := entry.Key
			if input == "" {
				input = "@" + entry.Type
			}
			res = RefResult{Input: input, Error: &errMsg, Status: StatusInvalid}
		} else {
			exp := &Expected{Title: entry.Title, Year: entry.Year}
			if a := strings.TrimSpace(entry.Author); a != "" {
				exp.Authors = splitAuthors(a)
			}
			res = verifyOne(entry.Identifier, getter, exp)
		}
		report.add(res)
	}
	return report
}

func verifyOne(ref string, getter PaperGetter, exp *Expected) RefResult {
	fail := func(status, msg string, r RefResult) RefResult {
		r.Status, r.Error = status, &msg
		return r
	}
	trimmed := strings.TrimSpace(ref)
	if trimmed == "" {
		return fail(StatusInvalid, "empty reference", RefResult{Input: ref})
	}

	resolvedID, resolvedType := sources.ExtractIdentifierInfo(trimmed, "")
	base := RefResult{Input: ref, ResolvedID: resolvedID, ResolvedType: resolvedType}
	if getter == nil {
		return fail(StatusUnknown, "no paper getter configured", base)
	}

	paper, err := getter(resolvedID, resolvedType)
	if err != nil && !errors.Is(err, models.ErrNotFound) {
		return fail(StatusUnknown, err.Error(), base)
	}
	if err != nil || paper == nil {
		msg := "paper not found"
		if err != nil {
			msg = err.Error()
		}
		return fail(StatusNotFound, msg, base)
	}

	base.Paper = paper
	if exp != nil {
		if mm := CompareMetadata(*exp, paper); len(mm) > 0 {
			names := make([]string, len(mm))
			for i, m := range mm {
				names[i] = m.Field
			}
			base.Mismatches = mm
			return fail(StatusMismatch, "metadata mismatch: "+strings.Join(names, ", "), base)
		}
	}
	base.Found, base.Status = true, StatusFound
	return base
}

var (
	// DOIs cannot contain whitespace, so " #" safely starts a comment.
	bulletRe = regexp.MustCompile(`^[-*]\s+`)
)

// ParseDOIFile parses a newline-delimited list of references/DOIs. It skips blank lines
// and # comments, strips leading "- "/"* " bullets and inline " # comment" (a '#'
// at line start or preceded by whitespace; '#' inside a DOI is kept).
// Limitation: in "id|title" lines a " #" inside the title is also treated as a comment.
func ParseDOIFile(text string) []string {
	var refs []string
	for _, line := range strings.Split(text, "\n") {
		line = bulletRe.ReplaceAllString(strings.TrimSpace(line), "")
		for i := 0; i < len(line); i++ {
			if line[i] == '#' && (i == 0 || line[i-1] == ' ' || line[i-1] == '\t') {
				line = line[:i]
				break
			}
		}
		if line = strings.TrimSpace(line); line != "" {
			refs = append(refs, line)
		}
	}
	return refs
}

// FormatSummary returns a compact text summary of a verification Report.
func FormatSummary(report Report) string {
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Verified %d reference(s): %d found, %d not found", report.Total, report.Found, report.NotFound))
	for _, c := range []struct {
		n int
		s string
	}{{report.Mismatch, "mismatch"}, {report.Unknown, "unknown"}, {report.Invalid, "invalid"}} {
		if c.n > 0 {
			sb.WriteString(fmt.Sprintf(", %d %s", c.n, c.s))
		}
	}
	sb.WriteByte('\n')
	for _, w := range report.Warnings {
		sb.WriteString("WARNING " + w + "\n")
	}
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
	label := "NOT FOUND"
	switch r.Status {
	case StatusMismatch:
		label = "MISMATCH"
		parts := make([]string, len(r.Mismatches))
		for i, m := range r.Mismatches {
			parts[i] = fmt.Sprintf("%s: expected %q, got %q", m.Field, m.Expected, m.Got)
		}
		errMsg = strings.Join(parts, "; ")
	case StatusUnknown:
		label = "UNKNOWN"
	case StatusInvalid:
		label = "INVALID"
	}
	return fmt.Sprintf("%s %s (%s)", label, r.Input, errMsg)
}

var bibStartRe = regexp.MustCompile(`@([A-Za-z]+)\s*[{(]`)

// entryStartAt reports whether text[j:] is, after optional blanks, "@type{" or "@type(".
func entryStartAt(text string, j int) (int, bool) {
	for j < len(text) && (text[j] == ' ' || text[j] == '\t') {
		j++
	}
	if j < len(text) && text[j] == '@' {
		if loc := bibStartRe.FindStringIndex(text[j:]); loc != nil && loc[0] == 0 {
			return j, true
		}
	}
	return 0, false
}

// ParseBib extracts entries and their DOI/arXiv identifiers from BibTeX text.
// Entries lacking any supported identifier are returned with a non-empty Error field.
// An unterminated entry is closed at the next line starting with "@type{"/"@type("
// (or EOF) and returned with ParseError set, so later entries are not lost.
func ParseBib(text string) []BibEntry {
	entries, _ := ParseBibChecked(text)
	return entries
}

// ParseBibChecked is ParseBib plus warnings when the number of parsed entries differs
// from the number of "@type{" occurrences (comment/string/preamble excluded).
func ParseBibChecked(text string) ([]BibEntry, []string) {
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
		unterminated := false
		for i < n && depth > 0 {
			ch := text[i]
			if ch == '\\' && i+1 < n {
				i += 2
				continue
			}
			if ch == '\n' {
				if j, ok := entryStartAt(text, i+1); ok {
					i = j
					unterminated = true
					break
				}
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
		if i >= n && depth > 0 {
			unterminated = true
		}
		body := text[bodyStart:min(i, n)]
		if !unterminated && i < n && text[i] == closeDelim {
			i++
		}

		if entryType == "comment" || entryType == "preamble" || entryType == "string" || entryType == "" {
			continue
		}

		e := parseBibEntry(entryType, body)
		if unterminated {
			e.Identifier = ""
			e.ParseError = fmt.Sprintf("unterminated BibTeX entry %q (unbalanced braces/quotes)", e.Key)
			e.Error = e.ParseError
		}
		entries = append(entries, e)
	}

	want := 0
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "%") {
			continue
		}
		for _, m := range bibStartRe.FindAllStringSubmatch(line, -1) {
			switch strings.ToLower(m[1]) {
			case "comment", "preamble", "string":
			default:
				want++
			}
		}
	}
	var warnings []string
	if want != len(entries) {
		warnings = append(warnings, fmt.Sprintf("found %d '@type{' occurrences but parsed %d entries; some entries may have been dropped or merged", want, len(entries)))
	}
	return entries, warnings
}

var bibUnescape = strings.NewReplacer(`\_`, "_", `\&`, "&", `\%`, "%", `\#`, "#")

var doiPrefixRe = regexp.MustCompile(`(?i)^(?:doi:\s*|https?://(?:dx\.)?doi\.org/)`)

// unwrapBibIdent strips wrappers (outer braces/quotes, \url{}) and BibTeX escapes.
func unwrapBibIdent(s string) string {
	s = strings.TrimSpace(s)
	for {
		t := s
		if strings.HasPrefix(t, `\url{`) && strings.HasSuffix(t, "}") {
			t = t[5 : len(t)-1]
		}
		if len(t) >= 2 && ((t[0] == '{' && t[len(t)-1] == '}') || (t[0] == '"' && t[len(t)-1] == '"')) {
			t = t[1 : len(t)-1]
		}
		t = strings.TrimSpace(t)
		if t == s {
			break
		}
		s = t
	}
	return strings.TrimSpace(bibUnescape.Replace(s))
}

// cleanIdent strips wrappers (outer braces/quotes, \url{}), BibTeX escapes and
// doi:/doi.org prefixes. Legit DOI characters are never touched.
func cleanIdent(s string) string {
	return strings.TrimSpace(doiPrefixRe.ReplaceAllString(unwrapBibIdent(s), ""))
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
	entry.Title = strings.TrimSpace(fields["title"])
	entry.Author = strings.TrimSpace(fields["author"])
	entry.Year = yearRe.FindString(fields["year"])
	if entry.Year == "" {
		entry.Year = yearRe.FindString(fields["date"])
	}

	if doi := cleanIdent(fields["doi"]); doi != "" {
		entry.Identifier = doi
		return entry
	}

	if eprint := cleanIdent(fields["eprint"]); eprint != "" {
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

	if rawURL := unwrapBibIdent(fields["url"]); rawURL != "" {
		lowerURL := strings.ToLower(rawURL)
		if strings.Contains(lowerURL, "arxiv.org/abs/") || strings.Contains(lowerURL, "arxiv.org/pdf/") {
			entry.Identifier = rawURL
			return entry
		}
		// Keep doi.org URLs intact so ExtractIdentifierInfo drops query/fragment and decodes paths.
		if strings.Contains(lowerURL, "doi.org/") {
			entry.Identifier = rawURL
			return entry
		}
		if doi := strings.TrimSpace(doiPrefixRe.ReplaceAllString(rawURL, "")); strings.HasPrefix(strings.ToLower(doi), "10.") {
			entry.Identifier = doi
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
