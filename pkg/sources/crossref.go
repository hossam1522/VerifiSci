package sources

import (
	"context"
	"fmt"
	"html"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/hossam1522/VerifiSci/pkg/cache"
	"github.com/hossam1522/VerifiSci/pkg/models"
)

var crossrefBase = "https://api.crossref.org/works"

type crossrefResponse struct {
	Message struct {
		Items []crossrefWork `json:"items"`
	} `json:"message"`
}

type crossrefSingleResponse struct {
	Message crossrefWork `json:"message"`
}

type crossrefWork struct {
	Title           []string         `json:"title"`
	Author          []crossrefAuthor `json:"author"`
	DOI             string           `json:"DOI"`
	Publisher       string           `json:"publisher"`
	ContainerTitle  []string         `json:"container-title"`
	IsReferencedBy  int              `json:"is-referenced-by-count"`
	Volume          string           `json:"volume"`
	Issue           string           `json:"issue"`
	Page            string           `json:"page"`
	Abstract        string           `json:"abstract"`
	Issued          *crossrefDate    `json:"issued"`
	PublishedPrint  *crossrefDate    `json:"published-print"`
	PublishedOnline *crossrefDate    `json:"published-online"`
	Created         *crossrefDate    `json:"created"`
}

type crossrefAuthor struct {
	Given  string `json:"given"`
	Family string `json:"family"`
}

type crossrefDate struct {
	DateParts [][]int `json:"date-parts"`
}

func (d *crossrefDate) year() int {
	if d == nil || len(d.DateParts) == 0 || len(d.DateParts[0]) == 0 {
		return 0
	}
	return d.DateParts[0][0]
}

var markupTag = regexp.MustCompile(`<[^>]*>`)

// stripMarkup removes JATS/HTML tags, decodes entities and collapses whitespace.
func stripMarkup(s string) string {
	return strings.Join(strings.Fields(html.UnescapeString(markupTag.ReplaceAllString(s, " "))), " ")
}

func parseCrossRefWork(item crossrefWork) models.Paper {
	authors := []string{}
	for _, a := range item.Author {
		if name := strings.TrimSpace(a.Given + " " + a.Family); name != "" {
			authors = append(authors, name)
		}
	}

	title := ""
	if len(item.Title) > 0 {
		title = stripMarkup(item.Title[0])
	}

	journal := ""
	if len(item.ContainerTitle) > 0 {
		journal = stripMarkup(item.ContainerTitle[0])
	}

	yearStr := ""
	for _, d := range []*crossrefDate{item.Issued, item.PublishedPrint, item.PublishedOnline, item.Created} {
		if y := d.year(); y > 0 {
			yearStr = strconv.Itoa(y)
			break
		}
	}

	paperURL := ""
	if item.DOI != "" {
		paperURL = fmt.Sprintf("https://doi.org/%s", item.DOI)
	}

	abstract := stripMarkup(item.Abstract)
	if rest, ok := strings.CutPrefix(abstract, "Abstract "); ok {
		abstract = rest // JATS abstracts usually open with <jats:title>Abstract</jats:title>
	}

	return models.Paper{
		Title:     title,
		Authors:   authors,
		Year:      yearStr,
		DOI:       item.DOI,
		URL:       paperURL,
		Venue:     journal,
		Journal:   journal,
		Volume:    item.Volume,
		Issue:     item.Issue,
		Pages:     item.Page,
		Publisher: item.Publisher,
		Citations: item.IsReferencedBy,
		Abstract:  abstract,
		Source:    "crossref",
		BibTeXKey: models.MakeBibTeXKey(authors, yearStr, title),
		Type:      "article",
	}
}

func SearchCrossRef(query string, limit int, yearFrom string, yearTo string, sortOrder string) ([]models.Paper, error) {
	if limit <= 0 {
		limit = 10
	}
	cacheK := cache.Key("crossref_search", query, strconv.Itoa(limit), yearFrom, yearTo, sortOrder)
	if cached, ok := cache.Get[[]models.Paper](cacheK, time.Hour); ok {
		return *cached, nil
	}

	params := url.Values{}
	params.Set("query", query)
	params.Set("rows", strconv.Itoa(limit))
	if sortOrder == "citations" {
		params.Set("sort", "is-referenced-by-count")
	} else if sortOrder == "date" {
		params.Set("sort", "published")
	}

	var filterParts []string
	if yearFrom != "" {
		filterParts = append(filterParts, fmt.Sprintf("from-pub-date:%s-01-01", yearFrom))
	}
	if yearTo != "" {
		filterParts = append(filterParts, fmt.Sprintf("until-pub-date:%s-12-31", yearTo))
	}
	if len(filterParts) > 0 {
		params.Set("filter", strings.Join(filterParts, ","))
	}

	var resp crossrefResponse
	if err := fetchJSON(context.Background(), "crossref", fmt.Sprintf("%s?%s", crossrefBase, params.Encode()), nil, 3, &resp); err != nil {
		return nil, err
	}

	results := []models.Paper{}
	for _, item := range resp.Message.Items {
		results = append(results, parseCrossRefWork(item))
	}

	_ = cache.Set(cacheK, results)
	return results, nil
}

// GetCrossRefPaper looks a DOI up on Crossref. Errors wrap models.ErrNotFound on a
// definitive miss (404, empty record, or a returned DOI that differs from the request).
func GetCrossRefPaper(doi string) (*models.Paper, error) {
	cacheK := cache.Key("crossref_paper", strings.ToLower(doi))
	if cached, ok := cache.Get[models.Paper](cacheK, time.Hour); ok {
		return cached, nil
	}

	var resp crossrefSingleResponse
	if err := fetchJSON(context.Background(), "crossref", fmt.Sprintf("%s/%s", crossrefBase, url.PathEscape(doi)), nil, 3, &resp); err != nil {
		return nil, err
	}
	if len(resp.Message.Title) == 0 || !sameDOI(resp.Message.DOI, doi) {
		return nil, fmt.Errorf("crossref: no work with DOI %s: %w", doi, models.ErrNotFound)
	}

	paper := parseCrossRefWork(resp.Message)
	_ = cache.Set(cacheK, paper)
	return &paper, nil
}
