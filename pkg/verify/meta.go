package verify

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/hossam1522/VerifiSci/pkg/models"
	"github.com/hossam1522/VerifiSci/pkg/sources"
)

// Expected is the user-supplied metadata a record is compared against. Empty fields are
// not checked. Only the first author is compared.
type Expected struct {
	Title   string
	Authors []string
	Year    string
}

var (
	yearRe     = regexp.MustCompile(`\d{4}`)
	texAccent  = regexp.MustCompile("\\\\['\"`^~=.]\\s*\\{?\\\\?([A-Za-z])\\}?")
	texCmd     = regexp.MustCompile(`\\[A-Za-z]+\*?`)
	nonAlnum   = regexp.MustCompile(`[^\p{L}\p{N}]+`)
	foldAccent = strings.NewReplacer(
		"à", "a", "á", "a", "â", "a", "ã", "a", "ä", "a", "å", "a", "ā", "a", "æ", "ae",
		"ç", "c", "ć", "c", "č", "c", "è", "e", "é", "e", "ê", "e", "ë", "e", "ē", "e", "ě", "e",
		"ì", "i", "í", "i", "î", "i", "ï", "i", "ı", "i", "ğ", "g", "ł", "l", "ñ", "n", "ń", "n", "ň", "n",
		"ò", "o", "ó", "o", "ô", "o", "õ", "o", "ö", "o", "ø", "o", "œ", "oe",
		"ř", "r", "š", "s", "ś", "s", "ß", "ss", "ù", "u", "ú", "u", "û", "u", "ü", "u", "ů", "u",
		"ý", "y", "ÿ", "y", "ž", "z", "ź", "z", "ż", "z")
)

// normText lowercases, strips LaTeX accents/commands/braces, folds common Latin accents,
// drops punctuation and collapses whitespace.
func normText(s string) string {
	s = texAccent.ReplaceAllString(s, "$1")
	s = texCmd.ReplaceAllString(s, "")
	s = foldAccent.Replace(strings.ToLower(strings.NewReplacer("{", "", "}", "").Replace(s)))
	return strings.Join(strings.Fields(nonAlnum.ReplaceAllString(s, " ")), " ")
}

func tokenSet(s string) map[string]bool {
	m := map[string]bool{}
	for _, t := range strings.Fields(s) {
		m[t] = true
	}
	return m
}

// titleMatch: equal after normText, or token-set Jaccard similarity >= 0.9.
func titleMatch(a, b string) bool {
	a, b = normText(a), normText(b)
	if a == b {
		return true
	}
	sa, sb := tokenSet(a), tokenSet(b)
	inter := 0
	for t := range sa {
		if sb[t] {
			inter++
		}
	}
	union := len(sa) + len(sb) - inter
	return union > 0 && float64(inter)/float64(union) >= 0.9
}

func splitAuthors(s string) []string {
	var out []string
	for _, a := range regexp.MustCompile(`(?i)\s+and\s+`).Split(s, -1) {
		if a = strings.TrimSpace(a); a != "" && !strings.EqualFold(a, "others") {
			out = append(out, a)
		}
	}
	return out
}

// surname handles "Surname, Given" and "Given Surname".
func surname(a string) string {
	a = strings.TrimSpace(a)
	if i := strings.Index(a, ","); i >= 0 {
		return normText(a[:i])
	}
	if f := strings.Fields(a); len(f) > 0 {
		return normText(f[len(f)-1])
	}
	return ""
}

func subsetTokens(a, b string) bool { // every token of a is in b
	sb := tokenSet(b)
	for t := range tokenSet(a) {
		if !sb[t] {
			return false
		}
	}
	return a != ""
}

func authorMatch(exp, got string) bool {
	es, gs := surname(exp), surname(got)
	return subsetTokens(es, normText(got)) || subsetTokens(gs, normText(exp))
}

func isPreprint(p *models.Paper) bool {
	return strings.Contains(strings.ToLower(p.Type), "preprint") ||
		strings.EqualFold(p.Source, "arxiv") || (p.ArXivID != "" && p.DOI == "")
}

// CompareMetadata compares expected metadata with the record and returns the mismatches
// (nil when everything checked agrees). Fields empty on either side are skipped, since
// absence proves nothing. Rules: title equal after normText or Jaccard token similarity
// >= 0.9; first-author surname equal (accent/case-insensitive, either name order); year
// exact, except +-1 is tolerated when the record is a preprint (preprint vs published).
func CompareMetadata(exp Expected, got *models.Paper) []FieldMismatch {
	if got == nil {
		return nil
	}
	var out []FieldMismatch
	if strings.TrimSpace(exp.Title) != "" && strings.TrimSpace(got.Title) != "" && !titleMatch(exp.Title, got.Title) {
		out = append(out, FieldMismatch{"title", exp.Title, got.Title})
	}
	if len(exp.Authors) > 0 && len(got.Authors) > 0 && strings.TrimSpace(exp.Authors[0]) != "" && !authorMatch(exp.Authors[0], got.Authors[0]) {
		out = append(out, FieldMismatch{"author", exp.Authors[0], got.Authors[0]})
	}
	ey, gy := yearRe.FindString(exp.Year), yearRe.FindString(got.Year)
	if ey != "" && gy != "" && ey != gy {
		var a, b int
		fmt.Sscan(ey, &a)
		fmt.Sscan(gy, &b)
		if d := a - b; !(isPreprint(got) && (d == 1 || d == -1)) {
			out = append(out, FieldMismatch{"year", ey, gy})
		}
	}
	return out
}

// LintIssue is one offline problem found in a .bib file.
type LintIssue struct {
	Key     string `json:"key"`
	Kind    string `json:"kind"`
	Message string `json:"message"`
}

var doiShapeRe = regexp.MustCompile(`^10\.\d{4,9}/\S+$`)

// Lint reports offline problems: parse_error, duplicate_key, duplicate_doi, missing_year,
// missing_title, missing_author (not for @proceedings), invalid_doi and
// title_year_doi_conflict (same title+year under different DOIs). No network.
func Lint(entries []BibEntry) []LintIssue {
	var out []LintIssue
	add := func(key, kind, format string, a ...any) {
		out = append(out, LintIssue{key, kind, fmt.Sprintf(format, a...)})
	}
	keys := map[string]bool{}
	dois := map[string]string{}     // normalized DOI -> first key
	titleDOI := map[string]string{} // title|year -> first normalized DOI
	titleKey := map[string]string{}
	for _, e := range entries {
		if e.Key != "" {
			if keys[e.Key] {
				add(e.Key, "duplicate_key", "citation key %q used more than once", e.Key)
			}
			keys[e.Key] = true
		}
		if e.ParseError != "" {
			add(e.Key, "parse_error", "%s", e.ParseError)
			continue
		}
		if e.Year == "" {
			add(e.Key, "missing_year", "no year")
		}
		if e.Title == "" {
			add(e.Key, "missing_title", "no title")
		}
		if e.Author == "" && e.Type != "proceedings" {
			add(e.Key, "missing_author", "no author")
		}
		id, typ := "", ""
		if e.Identifier != "" {
			id, typ = sources.ExtractIdentifierInfo(e.Identifier, "")
		}
		if typ != "DOI" {
			continue
		}
		if !doiShapeRe.MatchString(id) {
			add(e.Key, "invalid_doi", "DOI %q does not look like 10.NNNN/suffix", id)
			continue
		}
		nd := strings.ToLower(id)
		if first, ok := dois[nd]; ok {
			add(e.Key, "duplicate_doi", "DOI %s already used by %q", nd, first)
		} else {
			dois[nd] = e.Key
		}
		if nt := normText(e.Title); nt != "" && e.Year != "" {
			k := nt + "|" + e.Year
			if prev, ok := titleDOI[k]; ok && prev != nd {
				add(e.Key, "title_year_doi_conflict", "same title and year as %q but different DOI (%s vs %s)", titleKey[k], nd, prev)
			} else if !ok {
				titleDOI[k], titleKey[k] = nd, e.Key
			}
		}
	}
	return out
}
