package verify

import (
	"fmt"
	"strings"
	"testing"

	"github.com/hossam1522/VerifiSci/pkg/models"
)

func TestParseBib(t *testing.T) {
	bib := `
% A comment line
@string{ieee = "IEEE"}
@preamble{"Some preamble"}

@article{scarselli2008,
  title = {The Graph Neural Network Model},
  author = {Franco Scarselli and M. Gori},
  doi = {10.1109/tnn.2008.2005605},
  year = {2008},
}

@book{quoted2020,
  title = "Quoted DOI Example",
  DOI = "10.1000/quoted.doi",
  year = 2020,
}

@misc{vaswani2017,
  title={Attention Is All You Need},
  eprint={1706.03762},
  archivePrefix={arXiv},
  year={2017},
}

@inproceedings{missing2021,
  title = {Paper Without Any ID},
  author = {Jane Doe},
  year = {2021},
}

@article{malformed_no_comma}
`
	entries := ParseBib(bib)
	if len(entries) != 5 {
		t.Fatalf("expected 5 parsed entries, got %d: %+v", len(entries), entries)
	}

	if entries[0].Key != "scarselli2008" || entries[0].Identifier != "10.1109/tnn.2008.2005605" || entries[0].Error != "" {
		t.Errorf("unexpected entry[0]: %+v", entries[0])
	}
	if entries[1].Key != "quoted2020" || entries[1].Identifier != "10.1000/quoted.doi" || entries[1].Error != "" {
		t.Errorf("unexpected entry[1]: %+v", entries[1])
	}
	if entries[2].Key != "vaswani2017" || entries[2].Identifier != "1706.03762" || entries[2].Error != "" {
		t.Errorf("unexpected entry[2]: %+v", entries[2])
	}
	if entries[3].Key != "missing2021" || entries[3].Identifier != "" || entries[3].Error == "" {
		t.Errorf("expected error entry for missing2021, got %+v", entries[3])
	}
	if entries[4].Key != "malformed_no_comma" || entries[4].Error == "" {
		t.Errorf("expected error entry for malformed entry, got %+v", entries[4])
	}
}

func TestVerifyRefsAndIdentifierAutoDetect(t *testing.T) {
	var seenCalls []string
	fakeGetter := func(id, idType string) (*models.Paper, error) {
		seenCalls = append(seenCalls, idType+":"+id)
		switch idType + ":" + id {
		case "DOI:10.1038/nature14539":
			return &models.Paper{
				Title:   "Deep learning",
				Authors: []string{"Yann LeCun", "Yoshua Bengio", "Geoffrey Hinton"},
				Year:    "2015",
				DOI:     "10.1038/nature14539",
			}, nil
		case "ARXIV:1706.03762":
			return &models.Paper{
				Title:   "Attention Is All You Need",
				Authors: []string{"Ashish Vaswani"},
				Year:    "2017",
				ArXivID: "1706.03762",
			}, nil
		default:
			return nil, fmt.Errorf("could not find paper with %s: %s: %w", idType, id, models.ErrNotFound)
		}
	}

	refs := []string{
		"10.1038/nature14539",
		"https://doi.org/10.1038/nature14539",
		"1706.03762",
		"https://arxiv.org/abs/1706.03762",
		"10.9999/fake.doi",
	}

	report := VerifyRefs(refs, fakeGetter)
	if report.Total != 5 || report.Found != 4 || report.NotFound != 1 {
		t.Fatalf("unexpected counts: total=%d found=%d not_found=%d", report.Total, report.Found, report.NotFound)
	}

	expectedCalls := []string{
		"DOI:10.1038/nature14539",
		"DOI:10.1038/nature14539",
		"ARXIV:1706.03762",
		"ARXIV:1706.03762",
		"DOI:10.9999/fake.doi",
	}
	for i, want := range expectedCalls {
		if seenCalls[i] != want {
			t.Errorf("call %d: got %q, want %q", i, seenCalls[i], want)
		}
	}

	if !report.Results[0].Found || report.Results[0].Error != nil || report.Results[0].Paper == nil {
		t.Errorf("expected results[0] found, got %+v", report.Results[0])
	}
	if report.Results[1].ResolvedID != "10.1038/nature14539" || report.Results[1].ResolvedType != "DOI" {
		t.Errorf("doi.org URL auto-detect failed: %+v", report.Results[1])
	}
	if report.Results[3].ResolvedID != "1706.03762" || report.Results[3].ResolvedType != "ARXIV" {
		t.Errorf("arxiv.org URL auto-detect failed: %+v", report.Results[3])
	}
	if report.Results[4].Found || report.Results[4].Paper != nil || report.Results[4].Error == nil {
		t.Errorf("expected results[4] not found with error, got %+v", report.Results[4])
	}

	lineFound := FormatResultLine(report.Results[0])
	if !strings.HasPrefix(lineFound, "FOUND 10.1038/nature14539 — Deep learning (2015)") {
		t.Errorf("unexpected FOUND format: %q", lineFound)
	}
	lineNotFound := FormatResultLine(report.Results[4])
	if !strings.HasPrefix(lineNotFound, "NOT FOUND 10.9999/fake.doi (") {
		t.Errorf("unexpected NOT FOUND format: %q", lineNotFound)
	}
}

func TestVerifyBibEntries(t *testing.T) {
	entries := ParseBib(`
@article{ok1, doi = {10.1038/nature14539}}
@misc{noid, title = {Missing ID}}
`)
	getter := func(id, idType string) (*models.Paper, error) {
		if id == "10.1038/nature14539" {
			return &models.Paper{Title: "Deep learning", Year: "2015", DOI: id}, nil
		}
		return nil, models.ErrNotFound
	}

	report := VerifyBibEntries(entries, getter)
	if report.Total != 2 || report.Found != 1 || report.Invalid != 1 {
		t.Fatalf("unexpected bib report counts: %+v", report)
	}
	if !report.Results[0].Found {
		t.Errorf("expected entry 0 found")
	}
	if report.Results[1].Found || report.Results[1].Error == nil {
		t.Errorf("expected entry 1 not found with error, got %+v", report.Results[1])
	}
}

func TestParseDOIFile(t *testing.T) {
	refs := ParseDOIFile("# comment\n\n10.1038/nature14539\n  # indented comment\n1706.03762\r\n")
	if len(refs) != 2 || refs[0] != "10.1038/nature14539" || refs[1] != "1706.03762" {
		t.Fatalf("unexpected ParseDOIFile output: %+v", refs)
	}
}
