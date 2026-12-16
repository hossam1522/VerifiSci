package verify

import (
	"fmt"
	"strings"
	"testing"

	"github.com/hossam1522/VerifiSci/pkg/models"
)

var realPaper = &models.Paper{Title: "Deep learning", Authors: []string{"Yann LeCun", "Yoshua Bengio"}, Year: "2015", DOI: "10.1038/nature14539"}

func getterFor(err error, p *models.Paper) PaperGetter {
	return func(id, typ string) (*models.Paper, error) { return p, err }
}

func TestStatuses(t *testing.T) {
	cases := []struct {
		name   string
		getter PaperGetter
		status string
		exit   int
	}{
		{"found", getterFor(nil, realPaper), StatusFound, 0},
		{"wrapped notfound", getterFor(fmt.Errorf("x: %w", models.ErrNotFound), nil), StatusNotFound, 1},
		{"nil paper", getterFor(nil, nil), StatusNotFound, 1},
		{"network", getterFor(fmt.Errorf("timeout"), nil), StatusUnknown, 2},
		{"nil getter", nil, StatusUnknown, 2},
	}
	for _, c := range cases {
		r := VerifyRefs([]string{"10.1038/nature14539"}, c.getter)
		if r.Results[0].Status != c.status || ExitCode(r) != c.exit || r.Results[0].Found != (c.status == StatusFound) {
			t.Errorf("%s: %+v exit=%d", c.name, r.Results[0], ExitCode(r))
		}
	}
	// definite failure beats inconclusive
	if ExitCode(Report{Total: 2, NotFound: 1, Unknown: 1}) != 1 {
		t.Error("not_found+unknown must exit 1")
	}
	if r := VerifyRefs([]string{"  "}, getterFor(nil, realPaper)); r.Results[0].Status != StatusInvalid || r.Invalid != 1 {
		t.Errorf("empty ref: %+v", r)
	}
}

func TestMetadataCheck(t *testing.T) {
	g := getterFor(nil, realPaper)
	cases := []struct {
		ref    string
		status string
		field  string
	}{
		{"10.1038/nature14539|Deep Learning|2015|LeCun", StatusFound, ""},
		{"10.1038/nature14539|Deep Learning|2015|Yann LeCun", StatusFound, ""},
		{"10.1038/nature14539|Deep Learning|2015|LeCun, Yann", StatusFound, ""},
		{"10.1038/nature14539", StatusFound, ""},
		{"10.1038/nature14539|A Fabricated Title About Cats|", StatusMismatch, "title"},
		{"10.1038/nature14539|Deep learning|2019", StatusMismatch, "year"},
		{"10.1038/nature14539|Deep learning|2015|Smith", StatusMismatch, "author"},
	}
	for _, c := range cases {
		r := VerifyRefsWithOptions([]string{c.ref}, g, Options{CheckMetadata: true}).Results[0]
		if r.Status != c.status || (c.field != "" && (len(r.Mismatches) != 1 || r.Mismatches[0].Field != c.field)) || (c.field != "" && r.Found) {
			t.Errorf("%q: %+v", c.ref, r)
		}
	}
	// existence-only without the option: pipe ref is passed verbatim
	var seen string
	VerifyRefs([]string{"10.1/a|Title"}, func(id, _ string) (*models.Paper, error) { seen = id; return realPaper, nil })
	if !strings.Contains(seen, "|") {
		t.Errorf("without CheckMetadata ref must be verbatim, got %q", seen)
	}
}

func TestCompareMetadata(t *testing.T) {
	pre := &models.Paper{Title: "Attention Is All You Need", Authors: []string{"Vaswani, Ashish"}, Year: "2017", Source: "arxiv"}
	if mm := CompareMetadata(Expected{Year: "2018"}, pre); len(mm) != 0 {
		t.Errorf("preprint +-1 year tolerated: %v", mm)
	}
	if mm := CompareMetadata(Expected{Year: "2018"}, realPaper); len(mm) != 1 {
		t.Errorf("published year must be exact: %v", mm)
	}
	if mm := CompareMetadata(Expected{Title: `{A}ttention is {\textit{all}} you need!`, Authors: []string{"Vaswani"}}, pre); len(mm) != 0 {
		t.Errorf("latex title/author: %v", mm)
	}
	acc := &models.Paper{Title: "Über Zürich", Authors: []string{"Jürgen Schmidhuber"}, Year: "2000"}
	if mm := CompareMetadata(Expected{Title: `{\"U}ber Z\"urich`, Authors: []string{`Schmidhuber, J{\"u}rgen`}}, acc); len(mm) != 0 {
		t.Errorf("accents: %v", mm)
	}
}

func TestBrokenThenGood(t *testing.T) {
	bib := "@article{broken,\n  title = {Unclosed,\n  doi = {10.1/x},\n\n@article{good,\n  title = {Deep learning},\n  doi = {10.1038/nature14539},\n  year = {2015}\n}\n"
	entries, warns := ParseBibChecked(bib)
	if len(entries) != 2 || len(warns) != 0 {
		t.Fatalf("%+v %v", entries, warns)
	}
	if entries[0].Key != "broken" || entries[0].ParseError == "" || entries[1].Key != "good" || entries[1].ParseError != "" {
		t.Fatalf("%+v", entries)
	}
	r := VerifyBibEntries(entries, getterFor(nil, realPaper))
	if r.Results[0].Status != StatusInvalid || r.Results[0].Found || r.Results[1].Status != StatusFound || ExitCode(r) == 0 {
		t.Errorf("%+v", r)
	}
	// EOF while open
	e := ParseBib("@article{a, title={x")
	if len(e) != 1 || e[0].ParseError == "" {
		t.Errorf("eof: %+v", e)
	}
}

func TestBibIdentifierHygiene(t *testing.T) {
	cases := map[string]string{
		`{10.1000/a\_b\&c\%d\#e}`:           "10.1000/a_b&c%d#e",
		`"doi:10.1000/xyz"`:                 "10.1000/xyz",
		`{https://doi.org/10.1000/xyz}`:     "10.1000/xyz",
		`{\url{https://doi.org/10.1/z}}`:    "10.1/z",
		`{10.1002/(SICI)1097<2>3.0.CO;2-:}`: "10.1002/(SICI)1097<2>3.0.CO;2-:",
	}
	for in, want := range cases {
		e := ParseBib("@article{k, doi = " + in + "}")
		if len(e) != 1 || e[0].Identifier != want {
			t.Errorf("%s: got %+v want %s", in, e, want)
		}
	}
	e := ParseBib(`@misc{k, eprint = {1706.03762}, archivePrefix={arXiv}, url={https://doi.org/10.1/q}}`)
	if e[0].Identifier != "arXiv:1706.03762" && e[0].Identifier != "1706.03762" {
		t.Errorf("%+v", e)
	}
	u := ParseBib(`@misc{u, title={Deep learning}, year={2015}, url={https://doi.org/10.1038/nature14539?via=ihub#top}}`)
	if len(u) != 1 || !strings.HasPrefix(u[0].Identifier, "https://doi.org/10.1038/nature14539") {
		t.Fatalf("url fallback lost doi.org prefix: %+v", u)
	}
	r := VerifyBibEntries(u, func(id, typ string) (*models.Paper, error) {
		if id != "10.1038/nature14539" || typ != "DOI" {
			t.Fatalf("unexpected resolved id/type: %q %q", id, typ)
		}
		return realPaper, nil
	})
	if r.Found != 1 {
		t.Errorf("expected found=1 for doi.org url with query/fragment: %+v", r)
	}
}

func TestParseDOIFileHygiene(t *testing.T) {
	got := ParseDOIFile("- 10.1/a # note\n* 10.1/b#frag\n10.1002/(SICI)1097<2>3;2-:\n  # c\n10.1/c\t#x\n")
	want := []string{"10.1/a", "10.1/b#frag", "10.1002/(SICI)1097<2>3;2-:", "10.1/c"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("%q", got)
	}
}

func TestLint(t *testing.T) {
	entries := ParseBib(`
@article{a, title={Same}, author={X}, year={2020}, doi={10.1000/ONE}}
@article{a, title={Same}, author={X}, year={2020}, doi={10.1000/one}}
@article{c, title={Same}, author={X}, year={2020}, doi={10.1000/two}}
@article{d, doi={notadoi}}
@article{e, title={Z}
`)
	kinds := map[string]int{}
	for _, i := range Lint(entries) {
		kinds[i.Kind]++
	}
	for _, k := range []string{"duplicate_key", "duplicate_doi", "title_year_doi_conflict", "invalid_doi", "missing_year", "missing_title", "missing_author", "parse_error"} {
		if kinds[k] == 0 {
			t.Errorf("missing %s in %v", k, kinds)
		}
	}
}

func TestFormat(t *testing.T) {
	r := VerifyRefsWithOptions([]string{"10.1/a|Nope Nope Nope", "10.1/b"}, func(id, _ string) (*models.Paper, error) {
		if id == "10.1/a" {
			return realPaper, nil
		}
		return nil, fmt.Errorf("503")
	}, Options{CheckMetadata: true})
	s := FormatSummary(r)
	if !strings.Contains(s, "MISMATCH") || !strings.Contains(s, "UNKNOWN") || !strings.Contains(s, "1 mismatch, 1 unknown") {
		t.Error(s)
	}
}
