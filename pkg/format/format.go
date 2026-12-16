// Package format renders models.Paper as BibTeX, APA 7 and MLA 9 strings.
package format

import (
	"fmt"
	"strings"

	"github.com/hossam1522/VerifiSci/pkg/models"
)

var bibEscaper = strings.NewReplacer(`&`, `\&`, `%`, `\%`, `_`, `\_`, `#`, `\#`, `$`, `\$`)

// escapeBib escapes BibTeX-special characters and any unbalanced braces.
// Balanced braces are kept (they protect capitalisation in titles).
func escapeBib(s string) string {
	s = bibEscaper.Replace(s)
	var out []rune
	var open []int // indexes in out of unmatched '{'
	for _, r := range s {
		switch r {
		case '{':
			open = append(open, len(out))
			out = append(out, r)
		case '}':
			if len(open) > 0 {
				open = open[:len(open)-1]
				out = append(out, r)
			} else {
				out = append(out, '\\', '}')
			}
		default:
			out = append(out, r)
		}
	}
	for i := len(open) - 1; i >= 0; i-- { // insert backslashes right-to-left
		p := open[i]
		out = append(out[:p], append([]rune{'\\'}, out[p:]...)...)
	}
	return string(out)
}

func isConfVenue(s string) bool {
	s = strings.ToLower(s)
	for _, k := range []string{"conference", "proceedings", "workshop", "symposium"} {
		if strings.Contains(s, k) {
			return true
		}
	}
	return false
}

func entryType(p models.Paper) string {
	t := strings.ToLower(p.Type)
	switch {
	case strings.Contains(t, "proceeding") || strings.Contains(t, "conference"),
		p.Journal == "" && isConfVenue(p.Venue):
		return "inproceedings"
	case strings.Contains(t, "preprint"), p.Journal == "" && p.ArXivID != "":
		return "misc"
	case p.Journal != "", strings.Contains(t, "journal"), t == "article":
		return "article"
	}
	return "misc"
}

// BibTeX renders one entry. Field values are escaped with escapeBib except
// doi and url, which are emitted verbatim: they legitimately contain _ % & #
// and BibTeX styles/hyperref treat them as verbatim.
func BibTeX(paper models.Paper) string {
	citeKey := paper.BibTeXKey
	if citeKey == "" {
		citeKey = models.MakeBibTeXKey(paper.Authors, paper.Year, paper.Title)
	}
	eType := entryType(paper)
	venue := paper.Journal
	if venue == "" {
		venue = paper.Venue
	}

	type kv struct {
		k, v string
		raw  bool
	}
	fields := []kv{
		{"title", paper.Title, false},
		{"author", strings.Join(paper.Authors, " and "), false},
	}
	switch eType {
	case "article":
		fields = append(fields, kv{"journal", venue, false})
	case "inproceedings":
		fields = append(fields, kv{"booktitle", venue, false})
	}
	fields = append(fields,
		kv{"year", paper.Year, false},
		kv{"volume", paper.Volume, false},
		kv{"number", paper.Issue, false},
		kv{"pages", paper.Pages, false},
		kv{"publisher", paper.Publisher, false},
		kv{"eprint", paper.ArXivID, false},
		kv{"archivePrefix", func() string {
			if paper.ArXivID != "" {
				return "arXiv"
			}
			return ""
		}(), false},
		kv{"doi", paper.DOI, true},
		kv{"url", paper.URL, true},
	)

	var sb strings.Builder
	fmt.Fprintf(&sb, "@%s{%s,\n", eType, citeKey)
	for _, f := range fields {
		if f.v == "" {
			continue
		}
		v := f.v
		if !f.raw {
			v = escapeBib(v)
		}
		fmt.Fprintf(&sb, "  %s = {%s},\n", f.k, v)
	}
	sb.WriteString("}")
	return sb.String()
}

// BibTeXAll renders all papers, separated by blank lines, with unique cite
// keys (key, keya, keyb, ... keyz, keyaa, ...). Empty keys are generated.
func BibTeXAll(papers []models.Paper) string {
	used := map[string]bool{}
	entries := make([]string, 0, len(papers))
	for _, p := range papers {
		key := p.BibTeXKey
		if key == "" {
			key = models.MakeBibTeXKey(p.Authors, p.Year, p.Title)
		}
		base, cand := key, key
		for n := 1; used[cand]; n++ {
			cand = base + letterSuffix(n)
		}
		used[cand] = true
		p.BibTeXKey = cand
		entries = append(entries, BibTeX(p))
	}
	return strings.Join(entries, "\n\n")
}

// letterSuffix: 1->a, 26->z, 27->aa.
func letterSuffix(n int) string {
	var b []byte
	for ; n > 0; n = (n - 1) / 26 {
		b = append([]byte{byte('a' + (n-1)%26)}, b...)
	}
	return string(b)
}

// splitName returns (surname, given) from "Surname, Given" or "Given Surname".
func splitName(a string) (string, string) {
	a = strings.TrimSpace(a)
	if i := strings.Index(a, ","); i >= 0 {
		return strings.TrimSpace(a[:i]), strings.TrimSpace(a[i+1:])
	}
	f := strings.Fields(a)
	if len(f) <= 1 {
		return a, ""
	}
	return f[len(f)-1], strings.Join(f[:len(f)-1], " ")
}

// initials: "Jean-Paul Marie" -> "J.-P. M."
func initials(given string) string {
	var words []string
	for _, w := range strings.Fields(given) {
		parts := strings.Split(w, "-")
		for i, p := range parts {
			if r := []rune(strings.TrimRight(p, ".")); len(r) > 0 {
				parts[i] = string(r[0]) + "."
			} else {
				parts[i] = ""
			}
		}
		words = append(words, strings.Join(parts, "-"))
	}
	return strings.Join(words, " ")
}

func apaAuthor(a string) string {
	s, g := splitName(a)
	if g == "" {
		return s
	}
	return s + ", " + initials(g)
}

func apaAuthors(authors []string) string {
	var as []string
	for _, a := range authors {
		if strings.TrimSpace(a) != "" {
			as = append(as, apaAuthor(a))
		}
	}
	switch n := len(as); {
	case n == 0:
		return ""
	case n == 1:
		return as[0]
	case n == 2:
		return as[0] + ", & " + as[1]
	case n <= 20:
		return strings.Join(as[:n-1], ", ") + ", & " + as[n-1]
	default:
		return strings.Join(as[:19], ", ") + ", . . . " + as[n-1]
	}
}

// endSentence appends "." unless s already ends in terminal punctuation.
func endSentence(s string) string {
	if s == "" || strings.ContainsAny(s[len(s)-1:], ".?!") {
		return s
	}
	return s + "."
}

func venueOf(p models.Paper) string {
	if p.Journal != "" {
		return p.Journal
	}
	return p.Venue
}

// APA renders an APA 7 reference.
func APA(paper models.Paper) string {
	year := strings.TrimSpace(paper.Year)
	if year == "" {
		year = "n.d."
	}
	var parts []string
	title := endSentence(strings.TrimSpace(paper.Title))
	if au := apaAuthors(paper.Authors); au != "" {
		parts = append(parts, endSentence(au), "("+year+").")
		if title != "" {
			parts = append(parts, title)
		}
	} else {
		if title != "" {
			parts = append(parts, title)
		}
		parts = append(parts, "("+year+").")
	}
	if v := venueOf(paper); v != "" {
		s := v
		if paper.Volume != "" {
			s += ", " + paper.Volume
			if paper.Issue != "" {
				s += "(" + paper.Issue + ")"
			}
		}
		if paper.Pages != "" {
			s += ", " + paper.Pages
		}
		parts = append(parts, endSentence(s))
	}
	if paper.DOI != "" {
		parts = append(parts, "https://doi.org/"+paper.DOI)
	}
	return strings.Join(parts, " ")
}

func mlaAuthors(authors []string) string {
	var as []string
	for _, a := range authors {
		if strings.TrimSpace(a) != "" {
			as = append(as, a)
		}
	}
	if len(as) == 0 {
		return ""
	}
	s, g := splitName(as[0])
	first := s
	if g != "" {
		first = s + ", " + g
	}
	switch len(as) {
	case 1:
		return first
	case 2:
		s2, g2 := splitName(as[1])
		return first + ", and " + strings.TrimSpace(g2+" "+s2)
	}
	return first + ", et al"
}

// MLA renders an MLA 9 works-cited entry.
func MLA(paper models.Paper) string {
	var parts []string
	if au := mlaAuthors(paper.Authors); au != "" {
		parts = append(parts, endSentence(au))
	}
	if t := strings.TrimSpace(paper.Title); t != "" {
		if strings.ContainsAny(t[len(t)-1:], ".?!") {
			parts = append(parts, `"`+t+`"`)
		} else {
			parts = append(parts, `"`+t+`."`)
		}
	}
	var el []string
	if v := venueOf(paper); v != "" {
		el = append(el, v)
	}
	if paper.Volume != "" {
		el = append(el, "vol. "+paper.Volume)
	}
	if paper.Issue != "" {
		el = append(el, "no. "+paper.Issue)
	}
	year := strings.TrimSpace(paper.Year)
	if year == "" {
		year = "n.d."
	}
	el = append(el, year)
	if paper.Pages != "" {
		pp := "pp. "
		if !strings.ContainsAny(paper.Pages, "-–—,") {
			pp = "p. "
		}
		el = append(el, pp+paper.Pages)
	}
	parts = append(parts, endSentence(strings.Join(el, ", ")))
	if paper.DOI != "" {
		parts = append(parts, "doi:"+paper.DOI+".")
	}
	return strings.Join(parts, " ")
}

// CitationStyles are the styles accepted by Citations.
var CitationStyles = []string{"bibtex", "apa", "mla"}

// Citations renders papers in style (case-insensitive bibtex|apa|mla): BibTeX via
// BibTeXAll (unique keys), APA/MLA one citation per paragraph.
func Citations(papers []models.Paper, style string) (string, error) {
	render := map[string]func(models.Paper) string{"apa": APA, "mla": MLA}[strings.ToLower(style)]
	switch {
	case strings.EqualFold(style, "bibtex"):
		return BibTeXAll(papers), nil
	case render == nil:
		return "", fmt.Errorf("unsupported citation format %q (expected %s)", style, strings.Join(CitationStyles, ", "))
	}
	out := make([]string, len(papers))
	for i, p := range papers {
		out[i] = render(p)
	}
	return strings.Join(out, "\n\n"), nil
}
