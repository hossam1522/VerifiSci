package sources

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/hossam1522/VerifiSci/pkg/client"
	"github.com/hossam1522/VerifiSci/pkg/models"
	"github.com/hossam1522/VerifiSci/pkg/pdf"
)

// KnownSources are the source names SearchAll accepts.
var KnownSources = []string{"openalex", "crossref", "arxiv", "semantic"}

// SupportedIDTypes are the identifier types GetPaperDetails/ReadPaper accept.
var SupportedIDTypes = []string{"DOI", "ARXIV", "URL", "PMID", "CORPUSID"}

// KnownSortOrders are the sort values SearchAll accepts ("" means relevance).
var KnownSortOrders = []string{"relevance", "citations", "date"}

var defaultSources = []string{"openalex", "crossref", "arxiv"}

// fetchJSON GETs reqURL and decodes it into v. 404/410 wrap models.ErrNotFound; any
// other failure (network, 429, 5xx, bad JSON) is a plain error = lookup failed.
func fetchJSON(ctx context.Context, source, reqURL string, headers map[string]string, retries int, v any) error {
	body, err := client.SafeGetContext(ctx, reqURL, headers, retries)
	if client.IsNotFound(err) {
		return fmt.Errorf("%s: %w", source, models.ErrNotFound)
	}
	if err != nil {
		return fmt.Errorf("%s: %w", source, err)
	}
	if err := json.Unmarshal(body, v); err != nil {
		return fmt.Errorf("%s: decode response: %w", source, err)
	}
	return nil
}

func stripDOIPrefix(doi string) string {
	doi = strings.TrimSpace(doi)
	for _, p := range []string{"https://doi.org/", "http://doi.org/", "https://dx.doi.org/", "http://dx.doi.org/", "doi:"} {
		if len(doi) >= len(p) && strings.EqualFold(doi[:len(p)], p) {
			return doi[len(p):]
		}
	}
	return doi
}

// sameDOI compares DOIs case-insensitively (DOIs are case-insensitive by spec).
func sameDOI(a, b string) bool {
	a, b = stripDOIPrefix(a), stripDOIPrefix(b)
	return a != "" && strings.EqualFold(a, b)
}

func SearchAll(query string, limit int, yearFrom string, yearTo string, sortOrder string, sourcesList []string, semanticKey string) (*models.SearchResult, error) {
	if strings.TrimSpace(query) == "" {
		return nil, errors.New("empty search query")
	}
	if limit <= 0 {
		limit = 10
	}
	for _, y := range []string{yearFrom, yearTo} {
		if y != "" {
			if n, err := strconv.Atoi(y); err != nil || n < 1000 || n > 9999 {
				return nil, fmt.Errorf("invalid year %q (want YYYY)", y)
			}
		}
	}
	if sortOrder != "" && !slices.Contains(KnownSortOrders, sortOrder) {
		return nil, fmt.Errorf("unknown sort %q (known: %s)", sortOrder, strings.Join(KnownSortOrders, ", "))
	}

	var srcs []string
	for _, s := range sourcesList {
		s = strings.ToLower(strings.TrimSpace(s))
		if !slices.Contains(KnownSources, s) {
			return nil, fmt.Errorf("unknown source %q (known: %s)", s, strings.Join(KnownSources, ", "))
		}
		if !slices.Contains(srcs, s) {
			srcs = append(srcs, s)
		}
	}
	if len(srcs) == 0 {
		srcs = defaultSources
	}

	fetchLimit := max(limit, 5)
	type sourceResult struct {
		papers []models.Paper
		notes  []string
		err    error
	}
	res := make([]sourceResult, len(srcs))
	var wg sync.WaitGroup
	for i, s := range srcs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := &res[i]
			switch s {
			case "openalex":
				r.papers, r.err = SearchOpenAlex(query, fetchLimit, yearFrom, yearTo, sortOrder)
			case "crossref":
				r.papers, r.err = SearchCrossRef(query, fetchLimit, yearFrom, yearTo, sortOrder)
			case "arxiv":
				r.papers, r.notes, r.err = SearchArXiv(query, fetchLimit, yearFrom, yearTo, sortOrder, semanticKey)
			case "semantic":
				r.papers, r.err = SearchSemanticScholar(query, fetchLimit, yearFrom, yearTo, sortOrder, semanticKey)
			}
		}()
	}
	wg.Wait()

	result := &models.SearchResult{Query: query, Results: []models.Paper{}, SourcesUsed: srcs}
	var failures []string
	maxLen := 0
	for i, r := range res {
		for _, n := range r.notes {
			result.Errors = append(result.Errors, models.SourceError{Source: srcs[i], Error: n})
		}
		if r.err != nil {
			result.Errors = append(result.Errors, models.SourceError{Source: srcs[i], Error: r.err.Error()})
			failures = append(failures, r.err.Error())
		}
		maxLen = max(maxLen, len(r.papers))
	}

	seen := make(map[string]bool)
	for i := 0; i < maxLen; i++ {
		for _, r := range res {
			if i >= len(r.papers) {
				continue
			}
			p := r.papers[i]
			key := strings.ToLower(strings.TrimSpace(p.DOI))
			if key == "" {
				key = normalizeString(p.Title)
			}
			if key != "" && !seen[key] {
				seen[key] = true
				result.Results = append(result.Results, p)
			}
		}
	}

	if sortOrder == "citations" {
		sort.SliceStable(result.Results, func(i, j int) bool {
			return result.Results[i].Citations > result.Results[j].Citations
		})
	} else if sortOrder == "date" {
		sort.SliceStable(result.Results, func(i, j int) bool {
			return result.Results[i].Year > result.Results[j].Year
		})
	}

	if len(result.Results) > limit {
		result.Results = result.Results[:limit]
	}
	result.TotalResults = len(result.Results)

	if len(failures) == len(srcs) {
		return result, fmt.Errorf("all sources failed: %s", strings.Join(failures, "; "))
	}
	return result, nil
}

var (
	arxivIDPattern = regexp.MustCompile(`^(?i)(?:arxiv:)?(\d{4}\.\d{4,5}(?:v\d+)?|[a-z\-]+(?:\.[a-z\-]+)?/\d{7}(?:v\d+)?)$`)
	doiPattern     = regexp.MustCompile(`^10\.\d{4,9}/\S+$`)
	digitsPattern  = regexp.MustCompile(`^\d+$`)
)

func cutPrefixFold(s, prefix string) (string, bool) {
	if len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix) {
		return strings.TrimSpace(s[len(prefix):]), true
	}
	return s, false
}

// ExtractIdentifierInfo resolves identifier to (id, TYPE). doi.org and arxiv.org URLs
// (with or without scheme) are parsed with net/url: query and fragment are dropped and
// doi.org paths are URL-decoded. Other http(s) URLs are type URL. Bare DOIs are returned
// verbatim (no character stripping); "doi:", "arxiv:", "pmid:" and "corpusid:" prefixes
// are recognised. Otherwise idType is kept (default DOI).
func ExtractIdentifierInfo(identifier string, idType string) (resolvedID string, resolvedType string) {
	idType = strings.ToUpper(strings.TrimSpace(idType))
	id := strings.TrimSpace(identifier)

	for _, p := range [][2]string{{"doi:", "DOI"}, {"pmid:", "PMID"}, {"corpusid:", "CORPUSID"}} {
		if rest, ok := cutPrefixFold(id, p[0]); ok {
			return rest, p[1]
		}
	}

	raw := id
	lower := strings.ToLower(id)
	for _, h := range []string{"doi.org/", "dx.doi.org/", "arxiv.org/", "www.arxiv.org/", "export.arxiv.org/"} {
		if strings.HasPrefix(lower, h) {
			raw = "https://" + id
		}
	}
	if l := strings.ToLower(raw); strings.HasPrefix(l, "http://") || strings.HasPrefix(l, "https://") {
		u, err := url.Parse(raw)
		if err != nil || u.Host == "" {
			return id, "URL"
		}
		switch strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.") {
		case "doi.org", "dx.doi.org":
			return strings.TrimPrefix(u.Path, "/"), "DOI"
		case "arxiv.org", "export.arxiv.org":
			for _, seg := range []string{"/abs/", "/pdf/", "/html/"} {
				if rest, ok := strings.CutPrefix(u.Path, seg); ok {
					return strings.TrimSuffix(strings.Trim(rest, "/"), ".pdf"), "ARXIV"
				}
			}
		}
		return id, "URL"
	}

	if doiPattern.MatchString(id) {
		return id, "DOI"
	}
	if m := arxivIDPattern.FindStringSubmatch(id); len(m) > 1 {
		return m[1], "ARXIV"
	}
	if idType == "" {
		idType = "DOI"
	}
	return id, idType
}

type lookup struct {
	source        string
	authoritative bool
	fn            func() (*models.Paper, error)
}

// GetPaperDetails resolves an identifier to a paper. Sources tried, in order
// (* = authoritative for that type):
//
//	DOI:      semantic (with key), openalex*, crossref*
//	ARXIV:    arxiv*
//	PMID:     semantic (with key), openalex*
//	CORPUSID: semantic* (key required; without one -> lookup-failed error)
//	URL:      semantic (key required); never reported as not-found, since no source is
//	          authoritative for arbitrary URLs (doi.org / arxiv.org URLs become DOI/ARXIV)
//
// The first source that finds the paper wins. The error wraps models.ErrNotFound only
// when every authoritative source answered a definitive not-found, or the identifier is
// malformed for its type (e.g. not ^10.\d{4,9}/\S+$ for a DOI: it cannot exist).
// Otherwise (some authoritative source failed, unsupported type, missing key) the error
// is a plain lookup-failed error naming the failing sources.
func GetPaperDetails(identifier string, idType string, semanticKey string) (*models.Paper, error) {
	id, kind := ExtractIdentifierInfo(identifier, idType)
	invalid := func(what string) error {
		return fmt.Errorf("%q is not a valid %s: %w", id, what, models.ErrNotFound)
	}
	semantic := func(auth bool) lookup {
		return lookup{"semantic", auth, func() (*models.Paper, error) { return GetSemanticPaper(id, kind, semanticKey) }}
	}

	var lookups []lookup
	switch kind {
	case "DOI":
		if !doiPattern.MatchString(id) {
			return nil, invalid("DOI")
		}
		if semanticKey != "" {
			lookups = append(lookups, semantic(false))
		}
		lookups = append(lookups,
			lookup{"openalex", true, func() (*models.Paper, error) { return GetOpenAlexPaper(id) }},
			lookup{"crossref", true, func() (*models.Paper, error) { return GetCrossRefPaper(id) }})
	case "ARXIV":
		m := arxivIDPattern.FindStringSubmatch(id)
		if m == nil {
			return nil, invalid("arXiv ID")
		}
		id = m[1]
		lookups = append(lookups, lookup{"arxiv", true, func() (*models.Paper, error) { return GetArXivPaper(id, semanticKey) }})
	case "PMID":
		if !digitsPattern.MatchString(id) {
			return nil, invalid("PMID")
		}
		if semanticKey != "" {
			lookups = append(lookups, semantic(false))
		}
		lookups = append(lookups, lookup{"openalex", true, func() (*models.Paper, error) { return GetOpenAlexPaperByPMID(id) }})
	case "CORPUSID":
		if !digitsPattern.MatchString(id) {
			return nil, invalid("Semantic Scholar Corpus ID")
		}
		if semanticKey == "" {
			return nil, fmt.Errorf("CORPUSID lookups require a Semantic Scholar API key")
		}
		lookups = append(lookups, semantic(true))
	case "URL":
		if semanticKey == "" {
			return nil, fmt.Errorf("cannot resolve URL %q without a Semantic Scholar API key (only doi.org and arxiv.org URLs are resolvable keylessly)", id)
		}
		lookups = append(lookups, semantic(false))
	default:
		return nil, fmt.Errorf("unsupported identifier type %q (supported: %s)", kind, strings.Join(SupportedIDTypes, ", "))
	}

	var problems, authNames []string
	authTotal, authNotFound := 0, 0
	for _, l := range lookups {
		p, err := l.fn()
		if err == nil && p != nil {
			return p, nil
		}
		if err == nil {
			err = fmt.Errorf("%s: %w", l.source, models.ErrNotFound)
		}
		problems = append(problems, err.Error())
		if l.authoritative {
			authTotal++
			authNames = append(authNames, l.source)
			if errors.Is(err, models.ErrNotFound) {
				authNotFound++
			}
		}
	}
	if authTotal > 0 && authNotFound == authTotal {
		return nil, fmt.Errorf("%s %s not found in %s: %w", kind, id, strings.Join(authNames, ", "), models.ErrNotFound)
	}
	return nil, fmt.Errorf("lookup failed for %s %s: %s", kind, id, strings.Join(problems, "; "))
}

// truncateRunes cuts s to at most n runes, returning the kept text and the omitted rune count.
func truncateRunes(s string, n int) (string, int) {
	i := 0
	for pos := range s {
		if i == n {
			return s[:pos], utf8.RuneCountInString(s[pos:])
		}
		i++
	}
	return s, 0
}

// ReadPaper returns metadata plus PDF-derived text. maxChars counts characters (runes):
// -1 = unlimited, 0 = no full text, < -1 = validation error (nil result). Metadata or
// PDF problems do not fail the call; they are reported in result.Error (the metadata
// message says "not found" vs "lookup failed" as in GetPaperDetails).
func ReadPaper(identifier string, idType string, maxChars int, includeFullText bool, semanticKey string) (*models.ReadResult, error) {
	if maxChars < -1 {
		return nil, fmt.Errorf("invalid maxChars %d: must be -1 (unlimited) or >= 0", maxChars)
	}
	id, kind := ExtractIdentifierInfo(identifier, idType)

	result := &models.ReadResult{
		Identifier:   identifier,
		IDType:       kind,
		SourceOfText: "none",
	}

	paper, err := GetPaperDetails(identifier, idType, semanticKey)
	if err == nil && paper != nil {
		result.Metadata = paper
		result.Abstract = paper.Abstract
	} else {
		errStr := fmt.Sprintf("Metadata lookup error: %v", err)
		result.Error = &errStr
	}

	pdfURL := ""
	if m := arxivIDPattern.FindStringSubmatch(id); kind == "ARXIV" && m != nil {
		pdfURL = fmt.Sprintf("https://arxiv.org/pdf/%s.pdf", m[1])
	} else if paper != nil && paper.PDFURL != "" {
		pdfURL = paper.PDFURL
	}

	if pdfURL != "" {
		fullPDFText, err := pdf.DownloadAndExtractPDFText(pdfURL, 150000)
		if err == nil && fullPDFText != "" {
			result.SourceOfText = "pdf"

			conclusionSections := []string{
				"conclusion", "conclusions", "concluding remarks",
				"discussion and conclusion", "summary and conclusion",
				"conclusions and future work", "summary", "discussion",
			}
			result.Conclusions = pdf.ExtractSection(fullPDFText, conclusionSections, 5000)

			if includeFullText && maxChars != 0 {
				kept, omitted := fullPDFText, 0
				if maxChars > 0 {
					kept, omitted = truncateRunes(fullPDFText, maxChars)
				}
				result.FullText = kept
				if omitted > 0 {
					result.FullText = fmt.Sprintf(
						"%s\n\n[... Full text truncated at %d characters (%d chars omitted); a max-chars limit of -1 returns the complete text ...]",
						kept, maxChars, omitted,
					)
				}
			}
		} else if err != nil {
			if result.Error == nil {
				errStr := fmt.Sprintf("PDF extraction failed: %v", err)
				result.Error = &errStr
			} else {
				errStr := fmt.Sprintf("%s; PDF extraction failed: %v", *result.Error, err)
				result.Error = &errStr
			}
		}
	}

	return result, nil
}
