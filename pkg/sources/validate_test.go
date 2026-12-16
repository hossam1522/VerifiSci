package sources

import (
	"slices"
	"testing"
)

func TestValidateSearchParams(t *testing.T) {
	ok := []struct {
		limit          int
		from, to, sort string
	}{
		{1, "", "", "relevance"}, {50, "2020", "2020", "citations"}, {10, "1999", "", "date"},
	}
	for _, c := range ok {
		if err := ValidateSearchParams(c.limit, c.from, c.to, c.sort); err != nil {
			t.Errorf("%v: unexpected error %v", c, err)
		}
	}
	bad := []struct {
		limit          int
		from, to, sort string
	}{
		{0, "", "", "relevance"}, {51, "", "", "relevance"}, {10, "20", "", "relevance"},
		{10, "", "2020a", "relevance"}, {10, "2021", "2020", "relevance"}, {10, "", "", "bogus"}, {10, "", "", ""},
	}
	for _, c := range bad {
		if err := ValidateSearchParams(c.limit, c.from, c.to, c.sort); err == nil {
			t.Errorf("%v: expected error", c)
		}
	}
}

func TestResolveSourcesAndIDType(t *testing.T) {
	if got, _ := ResolveSources("all", false); !slices.Equal(got, []string{"openalex", "crossref", "arxiv"}) {
		t.Errorf("all without key = %v", got)
	}
	if got, _ := ResolveSources("ALL", true); !slices.Equal(got, []string{"openalex", "crossref", "arxiv", "semantic"}) {
		t.Errorf("all with key = %v", got)
	}
	if got, err := ResolveSources("ArXiv", false); err != nil || !slices.Equal(got, []string{"arxiv"}) {
		t.Errorf("arxiv = %v %v", got, err)
	}
	if _, err := ResolveSources("pubmed", false); err == nil {
		t.Error("expected unknown source error")
	}
	if got, err := NormalizeIDType("arxiv"); err != nil || got != "ARXIV" {
		t.Errorf("arxiv type = %q %v", got, err)
	}
	if got, _ := NormalizeIDType(""); got != "DOI" {
		t.Errorf("default type = %q", got)
	}
	if _, err := NormalizeIDType("isbn"); err == nil {
		t.Error("expected unsupported type error")
	}
}
