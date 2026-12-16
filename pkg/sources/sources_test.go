package sources

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/hossam1522/VerifiSci/pkg/client"
	"github.com/hossam1522/VerifiSci/pkg/models"
)

func init() { client.RetryBaseDelay = time.Millisecond }

// fake routes /openalex, /crossref, /arxiv and /semantic to per-test handlers and
// records every request path (decoded) so tests can assert on escaping.
type fake struct {
	openalex, crossref, arxiv, semantic http.HandlerFunc

	mu    sync.Mutex
	paths []string
}

func (f *fake) calls(prefix string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, p := range f.paths {
		if strings.HasPrefix(p, prefix) {
			out = append(out, p)
		}
	}
	return out
}

func setup(t *testing.T, f *fake) {
	t.Helper()
	// os.UserCacheDir: XDG_CACHE_HOME (Linux), HOME (macOS), LocalAppData (Windows).
	tmp := t.TempDir()
	for _, v := range []string{"XDG_CACHE_HOME", "HOME", "LocalAppData"} {
		t.Setenv(v, tmp)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.paths = append(f.paths, r.URL.Path+"?"+r.URL.RawQuery)
		f.mu.Unlock()
		var h http.HandlerFunc
		switch strings.SplitN(strings.TrimPrefix(r.URL.Path, "/"), "/", 2)[0] {
		case "openalex":
			h = f.openalex
		case "crossref":
			h = f.crossref
		case "arxiv":
			h = f.arxiv
		case "semantic":
			h = f.semantic
		}
		if h == nil {
			t.Errorf("unexpected request %s", r.URL)
			w.WriteHeader(500)
			return
		}
		h(w, r)
	}))
	t.Cleanup(srv.Close)
	saved := []string{openAlexBase, crossrefBase, arXivBase, semanticBase}
	openAlexBase, crossrefBase, arXivBase, semanticBase = srv.URL+"/openalex/works", srv.URL+"/crossref/works", srv.URL+"/arxiv/query", srv.URL+"/semantic"
	t.Cleanup(func() { openAlexBase, crossrefBase, arXivBase, semanticBase = saved[0], saved[1], saved[2], saved[3] })
}

func status(code int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if code == 429 {
			w.Header().Set("Retry-After", "3600") // longer than the cap: fail fast
		}
		w.WriteHeader(code)
	}
}

func jsonBody(v any) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { json.NewEncoder(w).Encode(v) }
}

func oaWork(doi, title string, year int, author string, cites int) map[string]any {
	return map[string]any{
		"id": "https://openalex.org/W1", "doi": "https://doi.org/" + doi, "title": title,
		"publication_year": year, "cited_by_count": cites,
		"authorships": []any{map[string]any{"author": map[string]any{"display_name": author}}},
		"ids":         map[string]any{"pmid": "https://pubmed.ncbi.nlm.nih.gov/123"},
	}
}

var nature = oaWork("10.1038/nature14539", "Deep learning", 2015, "Yann LeCun", 50000)

var crossrefNature = map[string]any{"message": map[string]any{
	"DOI": "10.1038/nature14539", "title": []string{"Deep learning"}, "publisher": "Springer",
	"container-title": []string{"Nature"}, "issued": map[string]any{"date-parts": [][]int{{2015, 5}}},
}}

func TestExtractIdentifierInfo(t *testing.T) {
	sici := "10.1002/(SICI)1097-4636(199908)46:2<174::AID-JBM5>3.0.CO;2-6"
	tests := []struct{ in, typ, wantID, wantType string }{
		{"https://arxiv.org/abs/physics/9901001", "", "physics/9901001", "ARXIV"},
		{"https://arxiv.org/pdf/2101.00001v2.pdf", "", "2101.00001v2", "ARXIV"},
		{"https://arxiv.org/abs/2101.00001?context=cs.LG", "", "2101.00001", "ARXIV"},
		{"arxiv.org/abs/2101.00001#x", "", "2101.00001", "ARXIV"},
		{"arXiv:2101.00001", "", "2101.00001", "ARXIV"},
		{"https://doi.org/10.1038/nature14539?x=1#frag", "", "10.1038/nature14539", "DOI"},
		{"https://dx.doi.org/10.1000%2Fabc%3Bdef", "", "10.1000/abc;def", "DOI"},
		{"doi.org/10.1038/nature14539", "", "10.1038/nature14539", "DOI"},
		{"doi:10.1038/nature14539", "", "10.1038/nature14539", "DOI"},
		{"DOI: 10.1038/nature14539", "", "10.1038/nature14539", "DOI"},
		{sici, "", sici, "DOI"},
		{"https://doi.org/10.1002/(SICI)1097-4636(199908)46:2%3C174::AID-JBM5%3E3.0.CO;2-6", "", sici, "DOI"},
		{"10.1016/0004-3702(80)90014-4", "DOI", "10.1016/0004-3702(80)90014-4", "DOI"},
		{"10.1038/nature14539#junk", "", "10.1038/nature14539#junk", "DOI"},
		{"PMID:123", "", "123", "PMID"},
		{"123", "pmid", "123", "PMID"},
		{"CorpusId:42", "", "42", "CORPUSID"},
		{"https://www.nature.com/articles/nature14539", "", "https://www.nature.com/articles/nature14539", "URL"},
		{"Attention is all you need", "", "Attention is all you need", "DOI"},
	}
	for _, tt := range tests {
		id, typ := ExtractIdentifierInfo(tt.in, tt.typ)
		if id != tt.wantID || typ != tt.wantType {
			t.Errorf("ExtractIdentifierInfo(%q, %q) = (%q, %q); want (%q, %q)", tt.in, tt.typ, id, typ, tt.wantID, tt.wantType)
		}
	}
}

func TestGetPaperDetailsDOIConfirmation(t *testing.T) {
	f := &fake{openalex: jsonBody(nature), crossref: jsonBody(crossrefNature)}
	setup(t, f)

	p, err := GetPaperDetails("10.1038/nature14539", "DOI", "")
	if err != nil || p.Title != "Deep learning" {
		t.Fatalf("exact DOI: %v %v", p, err)
	}
	for _, junk := range []string{"10.1038/nature14539#junk", "10.1038/nature14539?x=y"} {
		p, err := GetPaperDetails(junk, "DOI", "")
		if p != nil || !errors.Is(err, models.ErrNotFound) {
			t.Errorf("%q: want not found, got %v %v", junk, p, err)
		}
	}
	// The junk must reach the servers escaped, as part of the path.
	for _, want := range []string{"/openalex/works/doi:10.1038/nature14539#junk?", "/crossref/works/10.1038/nature14539?x=y?"} {
		found := false
		for _, c := range f.calls("/") {
			found = found || c == want
		}
		if !found {
			t.Errorf("no request with path %q in %v", want, f.calls("/"))
		}
	}
}

func TestGetPaperDetailsErrorClassification(t *testing.T) {
	cases := []struct {
		name               string
		openalex, crossref http.HandlerFunc
		wantFound          bool
		wantNotFound       bool
		wantMention        string
	}{
		{"both 404", status(404), status(404), false, true, ""},
		{"openalex 5xx crossref 404", status(503), status(404), false, false, "openalex"},
		{"openalex 429 crossref finds", status(429), jsonBody(crossrefNature), true, false, ""},
		{"openalex bad json crossref 404", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("{")) }, status(404), false, false, "decode"},
		{"empty record counts as not found", jsonBody(map[string]any{}), status(404), false, true, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			setup(t, &fake{openalex: c.openalex, crossref: c.crossref})
			p, err := GetPaperDetails("10.1038/nature14539", "", "")
			if c.wantFound {
				if err != nil || p == nil {
					t.Fatalf("want found, got %v", err)
				}
				return
			}
			if p != nil || err == nil {
				t.Fatalf("want error, got %v", p)
			}
			if errors.Is(err, models.ErrNotFound) != c.wantNotFound {
				t.Fatalf("ErrNotFound=%v, want %v: %v", errors.Is(err, models.ErrNotFound), c.wantNotFound, err)
			}
			if !strings.Contains(err.Error(), c.wantMention) {
				t.Fatalf("error %q should mention %q", err, c.wantMention)
			}
		})
	}

	t.Run("invalid DOI is not found without network", func(t *testing.T) {
		setup(t, &fake{})
		if _, err := GetPaperDetails("10.1/x", "DOI", ""); !errors.Is(err, models.ErrNotFound) {
			t.Fatal(err)
		}
	})
	t.Run("unsupported type is a plain error", func(t *testing.T) {
		setup(t, &fake{})
		if _, err := GetPaperDetails("978-3", "ISBN", ""); err == nil || errors.Is(err, models.ErrNotFound) {
			t.Fatal(err)
		}
	})
}

func TestPMIDAndCorpusID(t *testing.T) {
	f := &fake{openalex: jsonBody(nature)}
	setup(t, f)
	p, err := GetPaperDetails("123", "PMID", "")
	if err != nil || p.Title != "Deep learning" {
		t.Fatalf("PMID: %v %v", p, err)
	}
	if c := f.calls("/openalex/works/pmid:123"); len(c) != 1 {
		t.Fatalf("PMID request not via OpenAlex pmid: %v", f.calls("/"))
	}
	if _, err := GetPaperDetails("999", "PMID", ""); !errors.Is(err, models.ErrNotFound) {
		t.Fatalf("mismatched PMID should be not found: %v", err)
	}

	_, err = GetPaperDetails("42", "CORPUSID", "")
	if err == nil || errors.Is(err, models.ErrNotFound) || !strings.Contains(err.Error(), "API key") {
		t.Fatalf("CORPUSID without key: %v", err)
	}

	var gotHeaders http.Header
	f2 := &fake{semantic: func(w http.ResponseWriter, r *http.Request) {
		gotHeaders = r.Header.Clone()
		switch r.URL.Path {
		case "/semantic/paper/CorpusId:42":
			json.NewEncoder(w).Encode(map[string]any{"title": "A paper", "year": 2020})
		case "/semantic/paper/CorpusId:43":
			w.WriteHeader(404)
		default:
			w.Header().Set("Retry-After", "3600")
			w.WriteHeader(429)
		}
	}}
	setup(t, f2)
	if p, err := GetPaperDetails("42", "CORPUSID", "k"); err != nil || p.Title != "A paper" {
		t.Fatalf("CORPUSID with key: %v %v", p, err)
	}
	if ua := gotHeaders.Get("User-Agent"); strings.Contains(ua, "Postman") || gotHeaders.Get("x-api-key") != "k" || strings.Contains(gotHeaders.Get("Accept-Encoding"), "br") {
		t.Fatalf("bad semantic headers: %v", gotHeaders)
	}
	if _, err := GetPaperDetails("43", "CORPUSID", "k"); !errors.Is(err, models.ErrNotFound) {
		t.Fatalf("semantic 404: %v", err)
	}
	if _, err := GetPaperDetails("44", "CORPUSID", "k"); err == nil || errors.Is(err, models.ErrNotFound) {
		t.Fatalf("semantic 429 must be lookup failed: %v", err)
	}
}

func TestReadPaperMaxChars(t *testing.T) {
	if r, err := ReadPaper("10.1038/nature14539", "DOI", -2, true, ""); err == nil || r != nil {
		t.Fatalf("maxChars=-2: %v %v", r, err)
	}
	s := "héllo wörld ✓"
	for n := 0; n <= utf8.RuneCountInString(s)+1; n++ {
		kept, omitted := truncateRunes(s, n)
		if !utf8.ValidString(kept) || utf8.RuneCountInString(kept)+omitted != utf8.RuneCountInString(s) || utf8.RuneCountInString(kept) > n {
			t.Fatalf("truncateRunes(%d) = %q, %d", n, kept, omitted)
		}
	}
}

func arxivEntry(id, title, author string, year int) string {
	return fmt.Sprintf(`<entry><id>http://arxiv.org/abs/%s</id><title>%s</title><summary>s</summary><published>%d-01-01T00:00:00Z</published><author><name>%s</name></author></entry>`, id, title, year, author)
}

func arxivFeedHandler(entries ...string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `<?xml version="1.0"?><feed xmlns="http://www.w3.org/2005/Atom">%s</feed>`, strings.Join(entries, ""))
	}
}

func TestSearchAll(t *testing.T) {
	setup(t, &fake{})
	if _, err := SearchAll("x", 5, "", "", "", []string{"openalex", "bogus"}, ""); err == nil {
		t.Fatal("unknown source accepted")
	}

	setup(t, &fake{openalex: jsonBody(map[string]any{"results": []any{nature}}), crossref: status(500)})
	r, err := SearchAll("deep learning", 5, "", "", "", []string{"openalex", "crossref", "semantic"}, "")
	if err != nil || len(r.Results) != 1 || len(r.Errors) != 2 || r.Errors[0].Source != "crossref" || r.Errors[1].Source != "semantic" {
		t.Fatalf("partial failure: %+v %v", r, err)
	}

	setup(t, &fake{openalex: status(500)})
	r, err = SearchAll("deep learning", 5, "", "", "", []string{"openalex"}, "")
	if err == nil || r == nil || r.Results == nil || len(r.Errors) != 1 {
		t.Fatalf("all failed: %+v %v", r, err)
	}
	if b, _ := json.Marshal(r); !strings.Contains(string(b), `"results":[]`) {
		t.Fatalf("results must marshal as []: %s", b)
	}
}

func TestArXivSearchFiltersAndNotes(t *testing.T) {
	f := &fake{arxiv: arxivFeedHandler(), openalex: status(404)}
	setup(t, f)
	r, err := SearchAll(`graph "Neural Network" AND`, 5, "2019", "2020", "citations", []string{"arxiv"}, "")
	if err != nil || len(r.Errors) != 1 || !strings.Contains(r.Errors[0].Error, "sort=citations") {
		t.Fatalf("%+v %v", r, err)
	}
	q := f.calls("/arxiv")[0]
	if !strings.Contains(q, `all%3Agraph+AND+all%3A%22neural+network%22+AND+all%3Aand+AND+submittedDate%3A%5B201901010000+TO+202012312359%5D`) {
		t.Fatalf("bad arxiv query: %s", q)
	}
	// Different filters must not share a cache entry.
	if _, err := SearchAll(`graph "Neural Network" AND`, 5, "2021", "", "date", []string{"arxiv"}, ""); err != nil {
		t.Fatal(err)
	}
	calls := f.calls("/arxiv")
	if len(calls) != 2 || !strings.Contains(calls[1], "sortBy=submittedDate") || !strings.Contains(calls[1], "202101010000+TO+999912312359") {
		t.Fatalf("filters not applied / cached across filters: %v", calls)
	}
}

func TestArXivEnrichmentNoFalseMatch(t *testing.T) {
	entry := arxivEntry("2001.00001v1", "Deep Learning", "Alice Smith", 2020)
	search := map[string]any{"results": []any{
		nature, // same normalized title, but no author/year agreement
		oaWork("10.9/other", "Deep Learning for Robots", 2020, "Alice Smith", 7), // substring only
	}}
	f := &fake{arxiv: arxivFeedHandler(entry), openalex: func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/openalex/works/") {
			w.WriteHeader(404) // 10.48550/arXiv.2001.00001 unknown
			return
		}
		json.NewEncoder(w).Encode(search)
	}}
	setup(t, f)
	p, err := GetPaperDetails("2001.00001", "ARXIV", "")
	if err != nil || p.DOI != "" || p.Citations != 0 || p.Venue != "arXiv" {
		t.Fatalf("false match applied: %+v %v", p, err)
	}
	if len(f.calls("/openalex/works/doi:10.48550/arXiv.2001.00001")) != 1 {
		t.Fatalf("arXiv DOI lookup not attempted: %v", f.calls("/openalex"))
	}

	// Positive: exact title + author surname agreement is accepted.
	search = map[string]any{"results": []any{oaWork("10.5/real", "Deep learning.", 2021, "A. Smith", 12)}}
	setup(t, f)
	p, err = GetPaperDetails("2001.00001", "ARXIV", "")
	if err != nil || p.DOI != "10.5/real" || p.Citations != 12 {
		t.Fatalf("true match not applied: %+v %v", p, err)
	}

	// Unknown arXiv ID: definitive not found.
	setup(t, &fake{arxiv: arxivFeedHandler()})
	if _, err := GetPaperDetails("2001.99999", "ARXIV", ""); !errors.Is(err, models.ErrNotFound) {
		t.Fatalf("missing arXiv ID: %v", err)
	}
	// arXiv down: lookup failed.
	setup(t, &fake{arxiv: status(503)})
	if _, err := GetPaperDetails("2001.99999", "ARXIV", ""); err == nil || errors.Is(err, models.ErrNotFound) {
		t.Fatalf("arXiv 503: %v", err)
	}
}

func TestArXivEnrichmentIsBounded(t *testing.T) {
	var entries []string
	for i := range 15 {
		entries = append(entries, arxivEntry(fmt.Sprintf("2001.%05d", i), fmt.Sprintf("Paper %d", i), "X Y", 2020))
	}
	var inFlight, peak atomic.Int32
	f := &fake{arxiv: arxivFeedHandler(entries...), openalex: func(w http.ResponseWriter, r *http.Request) {
		n := inFlight.Add(1)
		defer inFlight.Add(-1)
		for {
			p := peak.Load()
			if n <= p || peak.CompareAndSwap(p, n) {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
		w.WriteHeader(404)
	}}
	setup(t, f)
	papers, _, err := SearchArXiv("paper", 15, "", "", "", "")
	if err != nil || len(papers) != 15 {
		t.Fatalf("%d %v", len(papers), err)
	}
	// Each enriched paper costs 2 OpenAlex calls (arXiv DOI + title search).
	if n := len(f.calls("/openalex")); n > 2*maxEnrich {
		t.Fatalf("%d openalex calls, want <= %d", n, 2*maxEnrich)
	}
	if peak.Load() > int32(enrichConcurrency) {
		t.Fatalf("peak concurrency %d > %d", peak.Load(), enrichConcurrency)
	}
}

func TestCrossrefParsing(t *testing.T) {
	p := parseCrossRefWork(crossrefWork{
		Title:          []string{"On <i>E. coli</i> &amp; friends"},
		ContainerTitle: []string{"Journal of Things"},
		Publisher:      "Big Publisher",
		Abstract:       "<jats:title>Abstract</jats:title><jats:p>We study &lt;stuff&gt;.</jats:p>",
		Created:        &crossrefDate{DateParts: [][]int{{2001}}},
		PublishedPrint: &crossrefDate{DateParts: [][]int{{1999}}},
	})
	if p.Title != "On E. coli & friends" || p.Abstract != "We study <stuff>." || p.Year != "1999" || p.Venue != "Journal of Things" || p.Publisher != "Big Publisher" {
		t.Fatalf("%+v", p)
	}
	p = parseCrossRefWork(crossrefWork{Issued: &crossrefDate{DateParts: [][]int{{2015, 5}}}, PublishedPrint: &crossrefDate{DateParts: [][]int{{2016}}}})
	if p.Year != "2015" {
		t.Fatalf("issued should win: %q", p.Year)
	}
}

func TestEmptyAuthorsMarshalAsArray(t *testing.T) {
	papers := []models.Paper{
		parseOpenAlexWork(openAlexWork{Title: "OA"}),
		parseCrossRefWork(crossrefWork{Title: []string{"CR"}}),
		parseArXivEntry(arXivEntry{ID: "http://arxiv.org/abs/2001.00001", Title: "AX"}),
		parseSemanticPaper(semanticPaper{Title: "S2"}),
	}
	for _, p := range papers {
		b, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(b), `"authors":[]`) {
			t.Errorf("%s: authors marshalled as null/missing in %s", p.Source, b)
		}
	}
}
