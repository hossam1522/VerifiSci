package format

import (
	"strings"
	"testing"

	"github.com/hossam1522/VerifiSci/pkg/models"
)

var full = models.Paper{
	Title: "Attention Is All You Need", Authors: []string{"Ashish Vaswani", "Noam Shazeer"},
	Year: "2017", DOI: "10.1234/test_doi", Journal: "Advances in Neural Information Processing Systems",
	Volume: "30", Issue: "2", Pages: "5998-6008", BibTeXKey: "Vaswani2017attention",
}

func TestAPA(t *testing.T) {
	tests := []struct {
		name string
		p    models.Paper
		want string
	}{
		{"full", full, "Vaswani, A., & Shazeer, N. (2017). Attention Is All You Need. Advances in Neural Information Processing Systems, 30(2), 5998-6008. https://doi.org/10.1234/test_doi"},
		{"nd", models.Paper{Title: "T", Authors: []string{"Doe, Jane Q."}}, "Doe, J. Q. (n.d.). T."},
		{"hyphen+single", models.Paper{Title: "T", Year: "2020", Authors: []string{"Jean-Paul Sartre", "Plato", "Li, X."}}, "Sartre, J.-P., Plato, & Li, X. (2020). T."},
		{"noauthor", models.Paper{Title: "Why?", Year: "2001", Journal: "J"}, "Why? (2001). J."},
		{"journal nodoi novol pages", models.Paper{Title: "T", Year: "2001", Authors: []string{"A B"}, Journal: "J", Pages: "1-2"}, "B, A. (2001). T. J, 1-2."},
	}
	for _, tc := range tests {
		if got := APA(tc.p); got != tc.want {
			t.Errorf("%s:\n got %q\nwant %q", tc.name, got, tc.want)
		}
	}
	var many []string
	for i := 0; i < 25; i++ {
		many = append(many, "A Z")
	}
	if got := APA(models.Paper{Title: "T", Year: "1", Authors: many}); got[:12] != "Z, A., Z, A." || !contains(got, ", . . . Z, A. (1).") {
		t.Errorf("21+ authors: %q", got)
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

func TestMLA(t *testing.T) {
	tests := []struct {
		name string
		p    models.Paper
		want string
	}{
		{"full", full, `Vaswani, Ashish, and Noam Shazeer. "Attention Is All You Need." Advances in Neural Information Processing Systems, vol. 30, no. 2, 2017, pp. 5998-6008. doi:10.1234/test_doi.`},
		{"nd", models.Paper{Title: "T", Authors: []string{"A B", "C D", "E F"}, Venue: "V"}, `B, A, et al. "T." V, n.d.`},
		{"noauthor", models.Paper{Title: "T", Year: "2020"}, `"T." 2020.`},
	}
	for _, tc := range tests {
		if got := MLA(tc.p); got != tc.want {
			t.Errorf("%s:\n got %q\nwant %q", tc.name, got, tc.want)
		}
	}
}

func TestBibTeX(t *testing.T) {
	tests := []struct {
		name string
		p    models.Paper
		want string
	}{
		{"article", full, "@article{Vaswani2017attention,\n  title = {Attention Is All You Need},\n  author = {Ashish Vaswani and Noam Shazeer},\n  journal = {Advances in Neural Information Processing Systems},\n  year = {2017},\n  volume = {30},\n  number = {2},\n  pages = {5998-6008},\n  doi = {10.1234/test_doi},\n}"},
		{"arxiv+escape", models.Paper{Title: "A & B: 50% of {C_D} } {", Authors: []string{"X Y"}, Year: "2021", ArXivID: "2101.00001", Type: "preprint", BibTeXKey: "k", URL: "https://x.org/a_b?c=1&d=2"},
			"@misc{k,\n  title = {A \\& B: 50\\% of {C\\_D} \\} \\{},\n  author = {X Y},\n  year = {2021},\n  eprint = {2101.00001},\n  archivePrefix = {arXiv},\n  url = {https://x.org/a_b?c=1&d=2},\n}"},
		{"conf", models.Paper{Title: "T", Venue: "Proc. of the Conference on X", Year: "2020", BibTeXKey: "k"},
			"@inproceedings{k,\n  title = {T},\n  booktitle = {Proc. of the Conference on X},\n  year = {2020},\n}"},
	}
	for _, tc := range tests {
		if got := BibTeX(tc.p); got != tc.want {
			t.Errorf("%s:\n got %q\nwant %q", tc.name, got, tc.want)
		}
	}
}

func TestBibTeXAllDedup(t *testing.T) {
	ps := []models.Paper{
		{Title: "Alpha", Authors: []string{"A Smith"}, Year: "2020"},
		{Title: "Alpha", Authors: []string{"A Smith"}, Year: "2020"},
		{Title: "Alpha", Authors: []string{"A Smith"}, Year: "2020", BibTeXKey: "Smith2020alpha"},
	}
	got := BibTeXAll(ps)
	for _, k := range []string{"@misc{Smith2020alpha,", "@misc{Smith2020alphaa,", "@misc{Smith2020alphab,"} {
		if !contains(got, k) {
			t.Errorf("missing %s in\n%s", k, got)
		}
	}
	if letterSuffix(26) != "z" || letterSuffix(27) != "aa" {
		t.Error("letterSuffix")
	}
}

func TestCitations(t *testing.T) {
	two := []models.Paper{full, full}
	bib, err := Citations(two, "BibTeX")
	if err != nil || !strings.Contains(bib, "{Vaswani2017attention,") || !strings.Contains(bib, "{Vaswani2017attentiona,") {
		t.Errorf("bibtex dedup keys missing: %v\n%s", err, bib)
	}
	apa, err := Citations(two, "apa")
	if err != nil || apa != APA(full)+"\n\n"+APA(full) {
		t.Errorf("apa = %q, %v", apa, err)
	}
	if _, err := Citations(two, "bogus"); err == nil {
		t.Error("expected error for unknown style")
	}
}
