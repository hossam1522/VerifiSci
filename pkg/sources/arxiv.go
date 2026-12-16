package sources

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/hossam1522/VerifiSci/pkg/cache"
	"github.com/hossam1522/VerifiSci/pkg/client"
	"github.com/hossam1522/VerifiSci/pkg/models"
)

var arXivBase = "https://export.arxiv.org/api/query"

type arXivFeed struct {
	XMLName xml.Name     `xml:"feed"`
	Entries []arXivEntry `xml:"entry"`
}

type arXivEntry struct {
	ID        string        `xml:"id"`
	Title     string        `xml:"title"`
	Summary   string        `xml:"summary"`
	Published string        `xml:"published"`
	Authors   []arXivAuthor `xml:"author"`
	DOI       string        `xml:"http://arxiv.org/schemas/atom doi"`
}

type arXivAuthor struct {
	Name string `xml:"name"`
}

var arxivVersion = regexp.MustCompile(`v\d+$`)

func arxivBaseID(id string) string {
	return strings.ToLower(arxivVersion.ReplaceAllString(id, ""))
}

func parseArXivEntry(entry arXivEntry) models.Paper {
	title := strings.Join(strings.Fields(entry.Title), " ")
	abstract := strings.Join(strings.Fields(entry.Summary), " ")

	authors := []string{}
	for _, a := range entry.Authors {
		if n := strings.TrimSpace(a.Name); n != "" {
			authors = append(authors, n)
		}
	}

	yearStr := ""
	if len(entry.Published) >= 4 {
		yearStr = entry.Published[:4]
	}

	rawID := strings.TrimSpace(entry.ID)
	arxivID := strings.TrimPrefix(rawID, "http://arxiv.org/abs/")
	arxivID = strings.TrimPrefix(arxivID, "https://arxiv.org/abs/")
	pdfURL := fmt.Sprintf("https://arxiv.org/pdf/%s.pdf", arxivID)

	return models.Paper{
		Title:     title,
		Authors:   authors,
		Year:      yearStr,
		DOI:       strings.TrimSpace(entry.DOI), // published-version DOI reported by arXiv itself
		URL:       rawID,
		Venue:     "arXiv",
		Citations: 0,
		Abstract:  abstract,
		Source:    "arxiv",
		PDFURL:    pdfURL,
		BibTeXKey: models.MakeBibTeXKey(authors, yearStr, title),
		Type:      "article",
		ArXivID:   arxivID,
	}
}

var nonWord = regexp.MustCompile(`[^\w\s]`)

func normalizeString(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(nonWord.ReplaceAllString(s, "")), " "))
}

func surname(name string) string {
	f := strings.Fields(normalizeString(name))
	if len(f) == 0 {
		return ""
	}
	return f[len(f)-1]
}

// sameWork accepts a title-search hit only on an exact normalized-title match plus
// agreement on at least one author surname or the year. No substring matching.
func sameWork(p, c *models.Paper) bool {
	if normalizeString(p.Title) == "" || normalizeString(p.Title) != normalizeString(c.Title) {
		return false
	}
	if p.Year != "" && p.Year == c.Year {
		return true
	}
	for _, a := range p.Authors {
		for _, b := range c.Authors {
			if s := surname(a); s != "" && s == surname(b) {
				return true
			}
		}
	}
	return false
}

// Enrichment budget (avoids the N+1 of one sequential, 3x-retried, 25s-timeout lookup
// per arXiv result): only the first maxEnrich papers are enriched, enrichConcurrency at a
// time, each with a single attempt per lookup and an enrichTimeout budget per paper.
var (
	maxEnrich         = 10
	enrichConcurrency = 4
	enrichTimeout     = 8 * time.Second
)

// EnrichPaperMetadata fills missing citations/DOI/venue of an arXiv paper from a lookup
// that identifies the same work: Semantic Scholar by arXiv ID (with key), OpenAlex by the
// arXiv-reported DOI or 10.48550/arXiv.<id>, else a strict OpenAlex title match (sameWork).
// With no confident match the paper is left untouched. A non-nil error means a lookup
// failed (the result should not be cached).
func EnrichPaperMetadata(paper *models.Paper, semanticKey string) error {
	ctx, cancel := context.WithTimeout(context.Background(), enrichTimeout)
	defer cancel()
	return enrichPaper(ctx, paper, semanticKey)
}

func enrichPaper(ctx context.Context, paper *models.Paper, semanticKey string) error {
	if paper == nil || paper.Title == "" || (paper.Citations > 0 && paper.DOI != "") {
		return nil
	}

	var match *models.Paper
	var failed error
	note := func(p *models.Paper, err error) {
		if err == nil && p != nil {
			match = p
		} else if err != nil && !errors.Is(err, models.ErrNotFound) {
			failed = err
		}
	}

	if paper.ArXivID != "" {
		if semanticKey != "" {
			note(getSemanticPaper(ctx, arxivBaseID(paper.ArXivID), "ARXIV", semanticKey, 1))
		}
		if match == nil {
			doi := paper.DOI
			if doi == "" {
				doi = "10.48550/arXiv." + arxivBaseID(paper.ArXivID)
			}
			note(getOpenAlexByDOI(ctx, doi, 1))
		}
	}
	if match == nil {
		hits, err := searchOpenAlex(ctx, paper.Title, 5, "", "", "relevance", 1)
		note(nil, err)
		for i := range hits {
			if sameWork(paper, &hits[i]) {
				match = &hits[i]
				break
			}
		}
	}
	if match == nil {
		return failed
	}

	if paper.Citations == 0 {
		paper.Citations = match.Citations
	}
	if paper.DOI == "" {
		paper.DOI = match.DOI
	}
	if (paper.Venue == "" || paper.Venue == "arXiv") && match.Venue != "" {
		paper.Venue = match.Venue
	}
	return nil
}

// enrichPapers enriches papers in place within the budget above and reports whether
// every attempted lookup completed (i.e. the result is safe to cache).
func enrichPapers(papers []models.Paper, semanticKey string) bool {
	sem := make(chan struct{}, enrichConcurrency)
	var wg sync.WaitGroup
	var failed atomic.Bool
	for i := range min(len(papers), maxEnrich) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			if EnrichPaperMetadata(&papers[i], semanticKey) != nil {
				failed.Store(true)
			}
		}()
	}
	wg.Wait()
	return !failed.Load()
}

var arxivQueryToken = regexp.MustCompile(`"[^"]*"|\S+`)

// arXivSearchParams builds the arXiv API query: every term (or "quoted phrase") is
// AND-ed as all:<term>, years become a submittedDate range, and sort maps to sortBy.
// notes lists filters arXiv cannot honour.
func arXivSearchParams(query, yearFrom, yearTo, sortOrder string) (url.Values, []string) {
	var terms []string
	for _, tok := range arxivQueryToken.FindAllString(query, -1) {
		// Lowercase so words like AND/OR/ANDNOT can't act as operators; drop syntax chars.
		t := strings.Join(strings.Fields(strings.ToLower(strings.NewReplacer(`"`, " ", "(", " ", ")", " ", ":", " ", "[", " ", "]", " ").Replace(tok))), " ")
		switch {
		case t == "":
		case strings.Contains(t, " "):
			terms = append(terms, `all:"`+t+`"`)
		default:
			terms = append(terms, "all:"+t)
		}
	}
	if yearFrom != "" || yearTo != "" {
		from, to := yearFrom, yearTo
		if from == "" {
			from = "1991"
		}
		if to == "" {
			to = "9999"
		}
		terms = append(terms, fmt.Sprintf("submittedDate:[%s01010000 TO %s12312359]", from, to))
	}

	params := url.Values{}
	params.Set("search_query", strings.Join(terms, " AND "))
	params.Set("start", "0")
	var notes []string
	switch sortOrder {
	case "date":
		params.Set("sortBy", "submittedDate")
		params.Set("sortOrder", "descending")
	case "citations":
		params.Set("sortBy", "relevance")
		notes = append(notes, "cannot honour sort=citations (arXiv has no citation counts); arXiv results fetched by relevance")
	default:
		params.Set("sortBy", "relevance")
	}
	return params, notes
}

// SearchArXiv searches arXiv. notes lists filters that arXiv cannot honour.
func SearchArXiv(query string, limit int, yearFrom, yearTo, sortOrder string, semanticKey string) (papers []models.Paper, notes []string, err error) {
	if limit <= 0 {
		limit = 10
	}
	params, notes := arXivSearchParams(query, yearFrom, yearTo, sortOrder)
	params.Set("max_results", strconv.Itoa(limit))

	cacheK := cache.Key("arxiv_search", params.Encode(), strconv.FormatBool(semanticKey != ""))
	if cached, ok := cache.Get[[]models.Paper](cacheK, time.Hour); ok {
		return *cached, notes, nil
	}

	feed, err := fetchArXiv(params)
	if err != nil {
		return nil, notes, err
	}

	results := []models.Paper{}
	for _, entry := range feed.Entries {
		results = append(results, parseArXivEntry(entry))
	}
	if enrichPapers(results, semanticKey) {
		_ = cache.Set(cacheK, results)
	}
	return results, notes, nil
}

func fetchArXiv(params url.Values) (*arXivFeed, error) {
	body, err := client.SafeGet(fmt.Sprintf("%s?%s", arXivBase, params.Encode()), nil, 3)
	if err != nil {
		return nil, fmt.Errorf("arxiv: %w", err)
	}
	var feed arXivFeed
	if err := xml.Unmarshal(body, &feed); err != nil {
		return nil, fmt.Errorf("arxiv: decode response: %w", err)
	}
	return &feed, nil
}

// GetArXivPaper fetches one arXiv paper. Errors wrap models.ErrNotFound when arXiv
// answers with no (matching) entry.
func GetArXivPaper(arxivID string, semanticKey string) (*models.Paper, error) {
	cacheK := cache.Key("arxiv_paper", strings.ToLower(arxivID), strconv.FormatBool(semanticKey != ""))
	if cached, ok := cache.Get[models.Paper](cacheK, time.Hour); ok {
		return cached, nil
	}

	params := url.Values{}
	params.Set("id_list", arxivID)
	params.Set("max_results", "1")
	feed, err := fetchArXiv(params)
	if err != nil {
		return nil, err
	}

	for _, e := range feed.Entries {
		p := parseArXivEntry(e)
		if arxivBaseID(p.ArXivID) != arxivBaseID(arxivID) {
			continue // e.g. legacy API error entries
		}
		papers := []models.Paper{p}
		if enrichPapers(papers, semanticKey) {
			_ = cache.Set(cacheK, papers[0])
		}
		return &papers[0], nil
	}
	return nil, fmt.Errorf("arxiv: no paper with ID %s: %w", arxivID, models.ErrNotFound)
}
