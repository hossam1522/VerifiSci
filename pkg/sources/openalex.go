package sources

import (
	"context"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/hossam1522/VerifiSci/pkg/cache"
	"github.com/hossam1522/VerifiSci/pkg/models"
)

var openAlexBase = "https://api.openalex.org/works"

type openAlexResponse struct {
	Results []openAlexWork `json:"results"`
}

type openAlexWork struct {
	ID                    string               `json:"id"`
	DOI                   string               `json:"doi"`
	Title                 string               `json:"title"`
	PublicationYear       int                  `json:"publication_year"`
	CitedByCount          int                  `json:"cited_by_count"`
	Authorships           []openAlexAuthorship `json:"authorships"`
	PrimaryLocation       *openAlexLocation    `json:"primary_location"`
	Biblio                openAlexBiblio       `json:"biblio"`
	HostVenue             *openAlexHostVenue   `json:"host_venue"`
	AbstractInvertedIndex map[string][]int     `json:"abstract_inverted_index"`
	IDs                   struct {
		PMID string `json:"pmid"`
	} `json:"ids"`
}

type openAlexAuthorship struct {
	Author struct {
		DisplayName string `json:"display_name"`
	} `json:"author"`
}

type openAlexLocation struct {
	PDFURL string          `json:"pdf_url"`
	Source *openAlexSource `json:"source"`
}

type openAlexSource struct {
	DisplayName string `json:"display_name"`
	HostOrg     string `json:"host_organization_name"`
}

type openAlexBiblio struct {
	Volume    string `json:"volume"`
	Issue     string `json:"issue"`
	FirstPage string `json:"first_page"`
	LastPage  string `json:"last_page"`
}

type openAlexHostVenue struct {
	Publisher string `json:"publisher"`
}

func reconstructAbstract(invertedIndex map[string][]int) string {
	if len(invertedIndex) == 0 {
		return ""
	}
	type wordPos struct {
		word string
		pos  int
	}
	var pairs []wordPos
	for w, positions := range invertedIndex {
		for _, pos := range positions {
			pairs = append(pairs, wordPos{word: w, pos: pos})
		}
	}
	sort.Slice(pairs, func(i, j int) bool {
		return pairs[i].pos < pairs[j].pos
	})
	words := make([]string, len(pairs))
	for i, p := range pairs {
		words[i] = p.word
	}
	return strings.Join(words, " ")
}

func parseOpenAlexWork(item openAlexWork) models.Paper {
	authors := []string{}
	for _, a := range item.Authorships {
		if a.Author.DisplayName != "" {
			authors = append(authors, a.Author.DisplayName)
		}
	}

	doi := strings.TrimPrefix(item.DOI, "https://doi.org/")
	yearStr := ""
	if item.PublicationYear > 0 {
		yearStr = strconv.Itoa(item.PublicationYear)
	}

	venue := ""
	pdfURL := ""
	if item.PrimaryLocation != nil {
		pdfURL = item.PrimaryLocation.PDFURL
		if item.PrimaryLocation.Source != nil {
			venue = item.PrimaryLocation.Source.DisplayName
		}
	}

	publisher := ""
	if item.HostVenue != nil && item.HostVenue.Publisher != "" {
		publisher = item.HostVenue.Publisher
	} else if item.PrimaryLocation != nil && item.PrimaryLocation.Source != nil {
		publisher = item.PrimaryLocation.Source.HostOrg
	}

	pages := ""
	if item.Biblio.FirstPage != "" || item.Biblio.LastPage != "" {
		pages = strings.Trim(fmt.Sprintf("%s-%s", item.Biblio.FirstPage, item.Biblio.LastPage), "-")
	}

	paperURL := item.DOI
	if paperURL == "" {
		paperURL = item.ID
	}

	abstract := reconstructAbstract(item.AbstractInvertedIndex)

	return models.Paper{
		Title:     item.Title,
		Authors:   authors,
		Year:      yearStr,
		DOI:       doi,
		URL:       paperURL,
		Venue:     venue,
		Journal:   venue,
		Volume:    item.Biblio.Volume,
		Issue:     item.Biblio.Issue,
		Pages:     pages,
		Publisher: publisher,
		Citations: item.CitedByCount,
		Abstract:  abstract,
		Source:    "openalex",
		PDFURL:    pdfURL,
		BibTeXKey: models.MakeBibTeXKey(authors, yearStr, item.Title),
		Type:      "article",
	}
}

func SearchOpenAlex(query string, limit int, yearFrom string, yearTo string, sortOrder string) ([]models.Paper, error) {
	return searchOpenAlex(context.Background(), query, limit, yearFrom, yearTo, sortOrder, 3)
}

func searchOpenAlex(ctx context.Context, query string, limit int, yearFrom string, yearTo string, sortOrder string, retries int) ([]models.Paper, error) {
	if limit <= 0 {
		limit = 10
	}
	cacheK := cache.Key("openalex_search", query, strconv.Itoa(limit), yearFrom, yearTo, sortOrder)
	if cached, ok := cache.Get[[]models.Paper](cacheK, time.Hour); ok {
		return *cached, nil
	}

	sortMap := map[string]string{
		"relevance": "relevance_score:desc",
		"citations": "cited_by_count:desc",
		"date":      "publication_date:desc",
	}
	oaSort, ok := sortMap[sortOrder]
	if !ok {
		oaSort = "relevance_score:desc"
	}

	params := url.Values{}
	params.Set("search", query)
	params.Set("per_page", strconv.Itoa(limit))
	params.Set("sort", oaSort)

	var filterParts []string
	if yearFrom != "" {
		if y, err := strconv.Atoi(yearFrom); err == nil {
			filterParts = append(filterParts, fmt.Sprintf("publication_year:>%d", y-1))
		}
	}
	if yearTo != "" {
		if y, err := strconv.Atoi(yearTo); err == nil {
			filterParts = append(filterParts, fmt.Sprintf("publication_year:<%d", y+1))
		}
	}
	if len(filterParts) > 0 {
		params.Set("filter", strings.Join(filterParts, ","))
	}

	var resp openAlexResponse
	if err := fetchJSON(ctx, "openalex", fmt.Sprintf("%s?%s", openAlexBase, params.Encode()), nil, retries, &resp); err != nil {
		return nil, err
	}

	results := []models.Paper{}
	for _, item := range resp.Results {
		results = append(results, parseOpenAlexWork(item))
	}

	_ = cache.Set(cacheK, results)
	return results, nil
}

// GetOpenAlexPaper looks a work up by DOI. Errors wrap models.ErrNotFound on a
// definitive miss (404, or the returned DOI differs from the requested one).
func GetOpenAlexPaper(doi string) (*models.Paper, error) {
	return getOpenAlexByDOI(context.Background(), doi, 3)
}

func getOpenAlexByDOI(ctx context.Context, doi string, retries int) (*models.Paper, error) {
	return getOpenAlexWork(ctx, "doi:"+doi, retries, func(w *openAlexWork) bool { return sameDOI(w.DOI, doi) })
}

// GetOpenAlexPaperByPMID looks a work up by PubMed ID (keyless).
func GetOpenAlexPaperByPMID(pmid string) (*models.Paper, error) {
	return getOpenAlexWork(context.Background(), "pmid:"+pmid, 3, func(w *openAlexWork) bool {
		return strings.HasSuffix(strings.TrimSuffix(w.IDs.PMID, "/"), "/"+pmid) // ids.pmid is a pubmed URL
	})
}

func getOpenAlexWork(ctx context.Context, oaID string, retries int, confirm func(*openAlexWork) bool) (*models.Paper, error) {
	cacheK := cache.Key("openalex_paper", strings.ToLower(oaID))
	if cached, ok := cache.Get[models.Paper](cacheK, time.Hour); ok {
		return cached, nil
	}

	var work openAlexWork
	if err := fetchJSON(ctx, "openalex", fmt.Sprintf("%s/%s", openAlexBase, url.PathEscape(oaID)), nil, retries, &work); err != nil {
		return nil, err
	}
	if work.Title == "" || !confirm(&work) {
		return nil, fmt.Errorf("openalex: no work matching %s: %w", oaID, models.ErrNotFound)
	}

	paper := parseOpenAlexWork(work)
	_ = cache.Set(cacheK, paper)
	return &paper, nil
}
