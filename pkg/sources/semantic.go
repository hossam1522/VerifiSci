package sources

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/hossam1522/VerifiSci/pkg/cache"
	"github.com/hossam1522/VerifiSci/pkg/models"
)

var semanticBase = "https://api.semanticscholar.org/graph/v1"

type semanticSearchResponse struct {
	Data []semanticPaper `json:"data"`
}

type semanticPaper struct {
	PaperID       string            `json:"paperId"`
	Title         string            `json:"title"`
	Year          int               `json:"year"`
	Abstract      string            `json:"abstract"`
	URL           string            `json:"url"`
	Venue         string            `json:"venue"`
	CitationCount int               `json:"citationCount"`
	Authors       []semanticAuthor  `json:"authors"`
	ExternalIDs   map[string]string `json:"externalIds"`
	OpenAccessPDF *semanticPDF      `json:"openAccessPdf"`
	Journal       *semanticJournal  `json:"journal"`
	TLDR          *semanticTLDR     `json:"tldr"`
}

type semanticAuthor struct {
	Name string `json:"name"`
}

type semanticPDF struct {
	URL string `json:"url"`
}

type semanticJournal struct {
	Name   string `json:"name"`
	Volume string `json:"volume"`
	Pages  string `json:"pages"`
}

type semanticTLDR struct {
	Text string `json:"text"`
}

func parseSemanticPaper(p semanticPaper) models.Paper {
	authors := []string{}
	for _, a := range p.Authors {
		if a.Name != "" {
			authors = append(authors, a.Name)
		}
	}

	doi := ""
	arxivID := ""
	if p.ExternalIDs != nil {
		doi = p.ExternalIDs["DOI"]
		arxivID = p.ExternalIDs["ArXiv"]
	}

	paperURL := p.URL
	if doi != "" {
		paperURL = fmt.Sprintf("https://doi.org/%s", doi)
	}

	pdfURL := ""
	if p.OpenAccessPDF != nil {
		pdfURL = p.OpenAccessPDF.URL
	}

	journalName := ""
	volume := ""
	pages := ""
	if p.Journal != nil {
		journalName = p.Journal.Name
		volume = p.Journal.Volume
		pages = p.Journal.Pages
	}

	yearStr := ""
	if p.Year > 0 {
		yearStr = strconv.Itoa(p.Year)
	}

	abstract := p.Abstract
	if abstract == "" && p.TLDR != nil {
		abstract = p.TLDR.Text
	}

	return models.Paper{
		Title:     p.Title,
		Authors:   authors,
		Year:      yearStr,
		DOI:       doi,
		URL:       paperURL,
		Venue:     p.Venue,
		Journal:   journalName,
		Volume:    volume,
		Pages:     pages,
		Citations: p.CitationCount,
		Abstract:  abstract,
		Source:    "semantic_scholar",
		PDFURL:    pdfURL,
		BibTeXKey: models.MakeBibTeXKey(authors, yearStr, p.Title),
		Type:      "article",
		ArXivID:   arxivID,
	}
}

// semanticIDPrefix maps our identifier types to Semantic Scholar's paper-ID prefixes.
var semanticIDPrefix = map[string]string{
	"DOI":      "DOI",
	"ARXIV":    "ARXIV",
	"PMID":     "PMID",
	"CORPUSID": "CorpusId",
	"URL":      "URL",
}

// errSemanticKeyRequired is a lookup failure (not a not-found): the source was not usable.
var errSemanticKeyRequired = errors.New("semantic: a Semantic Scholar API key is required")

// getSemanticHeaders sends only the API key; User-Agent/Accept come from pkg/client.
func getSemanticHeaders(apiKey string) map[string]string {
	return map[string]string{"x-api-key": apiKey}
}

func SearchSemanticScholar(query string, limit int, yearFrom string, yearTo string, sortOrder string, apiKey string) ([]models.Paper, error) {
	if apiKey == "" {
		return nil, errSemanticKeyRequired
	}
	if limit <= 0 {
		limit = 10
	}

	cacheK := cache.Key("semantic_search", query, strconv.Itoa(limit), yearFrom, yearTo, sortOrder, apiKey)
	if cached, ok := cache.Get[[]models.Paper](cacheK, 30*time.Minute); ok {
		return *cached, nil
	}

	params := url.Values{}
	params.Set("query", query)
	params.Set("limit", strconv.Itoa(limit))
	params.Set("fields", "title,authors,year,abstract,url,venue,externalIds,citationCount,publicationDate,openAccessPdf,journal")

	if yearFrom != "" || yearTo != "" {
		params.Set("year", yearFrom+"-"+yearTo)
	}

	if sortOrder == "citations" {
		params.Set("sort", "citationCount:desc")
	} else if sortOrder == "date" {
		params.Set("sort", "publicationDate:desc")
	}

	var resp semanticSearchResponse
	if err := fetchJSON(context.Background(), "semantic", fmt.Sprintf("%s/paper/search?%s", semanticBase, params.Encode()), getSemanticHeaders(apiKey), 3, &resp); err != nil {
		return nil, err
	}

	results := []models.Paper{}
	for _, item := range resp.Data {
		results = append(results, parseSemanticPaper(item))
	}

	_ = cache.Set(cacheK, results)
	return results, nil
}

// GetSemanticPaper looks a paper up by idType (DOI, ARXIV, PMID, CORPUSID, URL).
// 404 wraps models.ErrNotFound; a missing key or 429/5xx is a plain (lookup-failed) error.
func GetSemanticPaper(identifier string, idType string, apiKey string) (*models.Paper, error) {
	return getSemanticPaper(context.Background(), identifier, idType, apiKey, 3)
}

func getSemanticPaper(ctx context.Context, identifier string, idType string, apiKey string, retries int) (*models.Paper, error) {
	if apiKey == "" {
		return nil, errSemanticKeyRequired
	}
	idType = strings.ToUpper(idType)
	prefix, ok := semanticIDPrefix[idType]
	if !ok {
		return nil, fmt.Errorf("semantic: unsupported identifier type %q", idType)
	}

	cacheK := cache.Key("semantic_paper", strings.ToLower(identifier), idType, apiKey)
	if cached, ok := cache.Get[models.Paper](cacheK, time.Hour); ok {
		return cached, nil
	}

	params := url.Values{}
	params.Set("fields", "title,authors,year,abstract,url,venue,externalIds,citationCount,publicationDate,openAccessPdf,journal,referenceCount,tldr")

	reqURL := fmt.Sprintf("%s/paper/%s?%s", semanticBase, url.PathEscape(prefix+":"+identifier), params.Encode())
	var p semanticPaper
	if err := fetchJSON(ctx, "semantic", reqURL, getSemanticHeaders(apiKey), retries, &p); err != nil {
		return nil, err
	}
	if p.Title == "" || (idType == "DOI" && !sameDOI(p.ExternalIDs["DOI"], identifier)) {
		return nil, fmt.Errorf("semantic: no paper matching %s:%s: %w", prefix, identifier, models.ErrNotFound)
	}

	paper := parseSemanticPaper(p)
	_ = cache.Set(cacheK, paper)
	return &paper, nil
}
