package mcp

import (
	"github.com/hossam1522/VerifiSci/pkg/format"
	"github.com/hossam1522/VerifiSci/pkg/sources"
	"github.com/hossam1522/VerifiSci/pkg/verify"
)

type toolDefinition struct {
	Name         string         `json:"name"`
	Description  string         `json:"description"`
	InputSchema  map[string]any `json:"inputSchema"`
	OutputSchema map[string]any `json:"outputSchema,omitempty"`
}

type obj = map[string]any

func str(desc string) obj  { return obj{"type": "string", "description": desc} }
func arr(items obj) obj    { return obj{"type": "array", "items": items} }
func object(props obj) obj { return obj{"type": "object", "properties": props} }

var (
	strT, intT, boolT, anyObj = obj{"type": "string"}, obj{"type": "integer"}, obj{"type": "boolean"}, obj{"type": "object"}

	idTypeProp = obj{"type": "string", "description": "Identifier type (case-insensitive)", "enum": sources.SupportedIDTypes, "default": "DOI"}
	yearProp   = func(desc string) obj { return obj{"type": "string", "description": desc, "pattern": `^\d{4}$`} }
)

func withRequired(o obj, req ...string) obj {
	o["required"] = req
	return o
}

// toolDefinitions lists the tools; outputSchema is only advertised under ProtocolVersion.
func toolDefinitions(withOutputSchema bool) []toolDefinition {
	sourceEnum := append(append([]string{}, sources.KnownSources...), "all")
	searchErrors := arr(object(obj{"source": strT, "error": strT}))
	refResult := object(obj{
		"input": strT, "resolved_id": strT, "resolved_type": strT, "found": boolT,
		"paper": obj{"type": []string{"object", "null"}}, "error": obj{"type": []string{"string", "null"}},
		"status":     obj{"type": "string", "enum": []string{verify.StatusFound, verify.StatusNotFound, verify.StatusMismatch, verify.StatusUnknown, verify.StatusInvalid}},
		"mismatches": arr(object(obj{"field": strT, "expected": strT, "got": strT})),
	})

	tools := []toolDefinition{
		{
			Name: "search_papers",
			Description: "Search academic literature across OpenAlex, Crossref, arXiv, and (when configured) Semantic Scholar. " +
				"Per-source failures are listed in `errors`; the call is an error (isError) only when every requested source failed. " +
				"format=bibtex returns BibTeX entries with unique cite keys as text.",
			InputSchema: withRequired(object(obj{
				"query":     str("Search query string"),
				"limit":     obj{"type": "integer", "description": "Maximum number of results to return", "default": 10, "minimum": 1, "maximum": sources.MaxSearchLimit},
				"source":    obj{"type": "string", "description": "Data source to search", "enum": sourceEnum, "default": "openalex"},
				"year_from": yearProp("Filter results published from this year (YYYY)"),
				"year_to":   yearProp("Filter results published up to this year (YYYY); must be >= year_from"),
				"sort":      obj{"type": "string", "description": "Result sort order", "enum": sources.KnownSortOrders, "default": "relevance"},
				"format":    obj{"type": "string", "description": "Output format", "enum": []string{"json", "bibtex"}, "default": "json"},
			}), "query"),
			OutputSchema: withRequired(object(obj{
				"query": strT, "total_results": intT, "results": arr(anyObj), "sources_used": arr(strT),
				"errors": searchErrors, "bibtex": strT,
			}), "query", "total_results", "results"),
		},
		{
			Name: "get_paper",
			Description: "Fetch full bibliographic metadata for a paper by DOI, arXiv ID, URL, PMID, or Semantic Scholar Corpus ID. " +
				"Errors say either \"not found\" (definitive) or \"lookup failed\" (sources unreachable; proves nothing).",
			InputSchema: withRequired(object(obj{
				"identifier": str("Paper identifier (DOI, arXiv ID, URL, PMID, or Corpus ID)"),
				"type":       idTypeProp,
			}), "identifier"),
			OutputSchema: object(obj{"title": strT, "authors": arr(strT), "year": strT, "doi": strT, "url": strT, "source": strT}),
		},
		{
			Name: "read_paper",
			Description: "Read paper metadata, abstract, conclusions, and optionally full PDF text (when an open-access PDF is available, such as arXiv). " +
				"Full text is cut at max_chars characters with a truncation note.",
			InputSchema: withRequired(object(obj{
				"identifier":        str("Paper identifier (DOI, arXiv ID, URL, PMID, or Corpus ID)"),
				"type":              idTypeProp,
				"max_chars":         obj{"type": "integer", "description": "Maximum characters of full text (-1 for unlimited, 0 to omit)", "default": 20000, "minimum": -1},
				"include_full_text": obj{"type": "boolean", "description": "Whether to include extracted PDF full text", "default": true},
				"abstract_only":     obj{"type": "boolean", "description": "Return only metadata and abstract", "default": false},
				"conclusions_only":  obj{"type": "boolean", "description": "Return only metadata and conclusions", "default": false},
			}), "identifier"),
			OutputSchema: withRequired(object(obj{
				"identifier": strT, "id_type": strT, "metadata": obj{"type": []string{"object", "null"}},
				"abstract": strT, "full_text": strT, "conclusions": strT, "source_of_text": strT,
				"error": obj{"type": []string{"string", "null"}},
			}), "identifier"),
		},
		{
			Name: "cite_paper",
			Description: "Generate formatted citations (BibTeX, APA, or MLA) from verified paper metadata. " +
				"Pass `identifier` and/or `identifiers` (up to 25, same type); output is combined (BibTeX keys deduplicated). " +
				"Identifiers that fail are listed in `errors`; isError only when none could be cited.",
			InputSchema: object(obj{
				"identifier":  str("Paper identifier"),
				"identifiers": obj{"type": "array", "description": "Several paper identifiers", "items": strT, "maxItems": verify.MaxRefs},
				"type":        idTypeProp,
				"format":      obj{"type": "string", "description": "Citation format", "enum": format.CitationStyles, "default": "bibtex"},
			}),
			OutputSchema: withRequired(object(obj{
				"identifier": strT, "identifiers": arr(strT), "type": strT, "format": strT, "citation": strT,
				"errors": arr(object(obj{"identifier": strT, "error": strT})),
			}), "format", "citation", "errors"),
		},
		{
			Name: "verify_citations",
			Description: "Verify that references exist in academic databases (not whether they support a claim). " +
				"Give either `references` (up to 25 DOIs / arXiv IDs / doi.org or arxiv.org URLs; existence-only unless check_metadata, " +
				"which accepts \"id|title|year|first author\" and reports mismatches) or `bib` (BibTeX text, up to 200 entries; " +
				"title/author/year are always checked). Status per reference: found, not_found, mismatch, unknown (lookup failed), invalid. " +
				"For offline .bib checks without network use lint_bib.",
			InputSchema: object(obj{
				"references": obj{
					"type": "array", "description": "References to verify (max 25)", "items": strT,
					"minItems": 1, "maxItems": verify.MaxRefs,
				},
				"bib":            str("BibTeX file contents to verify (alternative to references)"),
				"check_metadata": obj{"type": "boolean", "description": "Treat references as \"id|title|year|first author\" and check that metadata", "default": false},
			}),
			OutputSchema: withRequired(object(obj{
				"total": intT, "found": intT, "not_found": intT, "unknown": intT, "mismatch": intT, "invalid": intT,
				"results": arr(refResult), "warnings": arr(strT),
			}), "total", "results"),
		},
		{
			Name: "lint_bib",
			Description: "Offline lint of BibTeX text (no network): parse errors, duplicate keys/DOIs, missing title/author/year, " +
				"malformed DOIs, same title+year under different DOIs.",
			InputSchema: withRequired(object(obj{"bib": str("BibTeX file contents")}), "bib"),
			OutputSchema: withRequired(object(obj{
				"entries": intT, "issues": arr(object(obj{"key": strT, "kind": strT, "message": strT})), "warnings": arr(strT),
			}), "entries", "issues"),
		},
	}
	if !withOutputSchema {
		for i := range tools {
			tools[i].OutputSchema = nil
		}
	}
	return tools
}
