package cli

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hossam1522/VerifiSci/pkg/models"
)

const fakeKey = "SECRET-KEY-DO-NOT-PRINT"

var deepLearning = models.Paper{
	Title: "Deep learning", Authors: []string{"Yann LeCun", "Yoshua Bengio"}, Year: "2015",
	DOI: "10.1038/nature14539", Source: "openalex", BibTeXKey: "lecun2015deep",
}

// fakes swaps the network lookups for offline fakes for one test.
func fakes(t *testing.T) *string {
	t.Helper()
	oldGet, oldSearch := getPaper, searchAll
	t.Cleanup(func() { getPaper, searchAll = oldGet, oldSearch })
	var gotKey string
	getPaper = func(id, idType, key string) (*models.Paper, error) {
		gotKey = key
		switch {
		case strings.EqualFold(id, deepLearning.DOI), id == "10.1/dup":
			p := deepLearning
			return &p, nil
		case strings.Contains(id, "outage"):
			return nil, errors.New("openalex: HTTP 503")
		default:
			return nil, fmt.Errorf("openalex: %w", models.ErrNotFound)
		}
	}
	searchAll = func(query string, limit int, yearFrom, yearTo, sortOrder string, srcs []string, key string) (*models.SearchResult, error) {
		gotKey = key
		if query == "outage" {
			return &models.SearchResult{Query: query, Results: []models.Paper{}, SourcesUsed: srcs,
				Errors: []models.SourceError{{Source: srcs[0], Error: "HTTP 429"}}}, errors.New("all sources failed")
		}
		return &models.SearchResult{Query: query, Results: []models.Paper{deepLearning, deepLearning}, TotalResults: 2, SourcesUsed: srcs}, nil
	}
	return &gotKey
}

func run(args ...string) (code int, stdout, stderr string) {
	var out, errb bytes.Buffer
	code = Execute(args, strings.NewReader(""), &out, &errb)
	return code, out.String(), errb.String()
}

func TestHelpNeverPrintsKeyButKeyIsUsed(t *testing.T) {
	t.Setenv("SEMANTIC_SCHOLAR_API_KEY", fakeKey)
	gotKey := fakes(t)
	for _, args := range [][]string{{"--help"}, {"search", "--help"}, {"verify", "--help"}, {"search"}, {"search", "--bogus-flag", "x"}} {
		_, out, errOut := run(args...)
		if strings.Contains(out+errOut, fakeKey) {
			t.Fatalf("%v leaked the API key:\n%s%s", args, out, errOut)
		}
	}
	if code, _, _ := run("search", "deep learning"); code != 0 || *gotKey != fakeKey {
		t.Fatalf("env key not used: code %d key %q", code, *gotKey)
	}
	if run("get", "--semantic-key", "flagkey", deepLearning.DOI); *gotKey != "flagkey" {
		t.Fatalf("--semantic-key should win over env, got %q", *gotKey)
	}
}

func TestExitCodes(t *testing.T) {
	fakes(t)
	dir := t.TempDir()
	write := func(name, s string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	torture := write("torture.bib", "@article{broken, title={Unclosed, doi={10.1/x}\n"+
		"@article{good, title={Deep learning}, author={LeCun, Yann}, year={2015}, doi={10.1038/nature14539}}\n")
	dups := write("dups.bib", "@article{a, title={Deep learning}, author={LeCun, Yann}, year={2015}, doi={10.1038/nature14539}}\n"+
		"@article{a, title={Deep learning}, author={LeCun, Yann}, year={2015}, doi={10.1038/nature14539}}\n")

	cases := []struct {
		name string
		args []string
		code int
		out  string // substring expected in stdout
	}{
		{"verify found", []string{"verify", "10.1038/nature14539"}, 0, `"status": "found"`},
		{"verify not found", []string{"verify", "10.9999/fake"}, 1, `"status": "not_found"`},
		{"verify lookup failed", []string{"verify", "10.1/outage"}, 2, `"status": "unknown"`},
		{"verify not found beats unknown", []string{"verify", "10.1/outage", "10.9999/fake"}, 1, ""},
		{"check-metadata ok", []string{"verify", "--check-metadata", "10.1038/nature14539|Deep learning|2015|LeCun"}, 0, ""},
		{"check-metadata wrong title", []string{"verify", "--check-metadata", "10.1038/nature14539|Shallow learning"}, 1, `"status": "mismatch"`},
		{"bib torture", []string{"verify", "--bib", torture}, 1, `"invalid": 1`},
		{"bib lint dups", []string{"verify", "--bib", dups, "--lint"}, 1, "duplicate"},
		{"lint needs bib", []string{"verify", "--lint", "10.1038/nature14539"}, 1, ""},
		{"verify json+text conflict", []string{"verify", "--json", "--text", "10.1038/nature14539"}, 1, ""},
		{"verify nothing", []string{"verify"}, 1, ""},
		{"search ok", []string{"search", "deep learning"}, 0, `"results"`},
		{"search all sources failed", []string{"search", "outage"}, 2, ""},
		{"search bogus source", []string{"search", "-s", "bogus", "x"}, 1, ""},
		{"search bad limit", []string{"search", "-n", "0", "x"}, 1, ""},
		{"search years reversed", []string{"search", "--year-from", "2020", "--year-to", "2010", "x"}, 1, ""},
		{"search text+bibtex conflict", []string{"search", "--text", "--bibtex", "x"}, 1, ""},
		{"search bibtex unique keys", []string{"search", "--format", "bibtex", "x"}, 0, "{lecun2015deepa,"},
		{"get empty id", []string{"get", "  "}, 1, ""},
		{"get not found", []string{"get", "10.9999/fake"}, 1, ""},
		{"get lookup failed", []string{"get", "10.1/outage"}, 2, ""},
		{"get bogus type", []string{"get", "-t", "isbn", "x"}, 1, ""},
		{"cite empty id", []string{"cite", ""}, 1, ""},
		{"cite bogus format", []string{"cite", "-f", "bogus", "10.1038/nature14539"}, 1, ""},
		{"cite batch unique keys", []string{"cite", "10.1038/nature14539", "10.1/dup"}, 0, "{lecun2015deepa,"},
		{"cite batch partial failure", []string{"cite", "10.1038/nature14539", "10.9999/fake"}, 1, "{lecun2015deep,"},
		{"read negative max-chars", []string{"read", "--max-chars", "-5", "10.1038/nature14539"}, 1, ""},
	}
	for _, c := range cases {
		code, out, errOut := run(c.args...)
		if code != c.code || !strings.Contains(out, c.out) {
			t.Errorf("%s: exit %d (want %d), stdout missing %q\nstdout: %s\nstderr: %s", c.name, code, c.code, c.out, out, errOut)
		}
		if c.code != 0 && c.out == "" && errOut == "" && out == "" {
			t.Errorf("%s: failed silently", c.name)
		}
	}
}
