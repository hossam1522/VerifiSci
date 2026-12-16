package cli

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/hossam1522/VerifiSci/pkg/format"
	"github.com/hossam1522/VerifiSci/pkg/mcp"
	"github.com/hossam1522/VerifiSci/pkg/sources"
	"github.com/spf13/cobra"
)

func (a *app) searchCmd() *cobra.Command {
	var (
		source, yearFrom, yearTo, sortOrder, outFormat string
		limit                                          int
		asJSON, asText, asBibTeX                       bool
	)
	cmd := &cobra.Command{
		Use:   "search <query>",
		Short: "Search for academic papers",
		Long: `Search for academic papers.

Sources that fail are reported on stderr as warnings (and in the JSON "errors" field).

Exit codes:
  0  search succeeded (possibly with some sources failing)
  1  invalid arguments
  2  every requested source failed`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			query := args[0]
			if strings.TrimSpace(query) == "" {
				return fail(1, "query must not be empty")
			}
			outFmt, err := pickFormat("json", []string{"json", "text", "bibtex"}, outFormat,
				flagIf(asJSON, "json"), flagIf(asText, "text"), flagIf(asBibTeX, "bibtex"))
			if err != nil {
				return err
			}
			if err := sources.ValidateSearchParams(limit, yearFrom, yearTo, sortOrder); err != nil {
				return fail(1, "%v", err)
			}
			sourceList, err := sources.ResolveSources(source, a.semanticKey != "")
			if err != nil {
				return fail(1, "%v", err)
			}

			result, err := searchAll(query, limit, yearFrom, yearTo, sortOrder, sourceList, a.semanticKey)
			if err != nil {
				if result != nil && len(result.Errors) > 0 {
					return fail(2, "every requested source failed:%s", mcp.SourceErrorLines(result.Errors))
				}
				return fail(1, "search failed: %v", err)
			}
			for _, e := range result.Errors {
				fmt.Fprintf(cmd.ErrOrStderr(), "Warning: %s: %s\n", e.Source, e.Error)
			}

			out := cmd.OutOrStdout()
			switch outFmt {
			case "bibtex":
				if len(result.Results) > 0 {
					fmt.Fprintln(out, format.BibTeXAll(result.Results))
				}
			case "text":
				for i, p := range result.Results {
					fmt.Fprintf(out, "%d. %s\n", i+1, p.Title)
					authorSummary := strings.Join(p.Authors, ", ")
					if len(p.Authors) > 5 {
						authorSummary = strings.Join(p.Authors[:5], ", ") + " et al."
					}
					fmt.Fprintf(out, "   Authors: %s\n", authorSummary)
					fmt.Fprintf(out, "   Year: %s | Citations: %d | Source: %s\n", p.Year, p.Citations, p.Source)
					for _, f := range [][2]string{{"DOI", p.DOI}, {"URL", p.URL}, {"PDF", p.PDFURL}} {
						if f[1] != "" {
							fmt.Fprintf(out, "   %s: %s\n", f[0], f[1])
						}
					}
					if p.Abstract != "" {
						fmt.Fprintf(out, "   Abstract: %s\n", clip(strings.ReplaceAll(p.Abstract, "\n", " "), 300, "..."))
					}
					fmt.Fprintln(out)
				}
			default:
				b, err := json.MarshalIndent(result, "", "  ")
				if err != nil {
					return fail(1, "serializing JSON: %v", err)
				}
				fmt.Fprintln(out, string(b))
			}
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVarP(&source, "source", "s", "openalex", "Source to search (openalex, crossref, arxiv, semantic, all)")
	f.IntVarP(&limit, "limit", "n", 10, fmt.Sprintf("Max results (1-%d)", sources.MaxSearchLimit))
	f.StringVar(&yearFrom, "year-from", "", "Filter from year (YYYY)")
	f.StringVar(&yearTo, "year-to", "", "Filter to year (YYYY, >= --year-from)")
	f.StringVar(&sortOrder, "sort", "relevance", "Sort order (relevance, citations, date)")
	f.StringVarP(&outFormat, "format", "f", "", "Output format: json (default), text, bibtex")
	f.BoolVarP(&asJSON, "json", "j", false, "Output as JSON (default; same as --format json)")
	f.BoolVarP(&asText, "text", "t", false, "Output as readable text (same as --format text)")
	f.BoolVarP(&asBibTeX, "bibtex", "b", false, "Output as BibTeX with unique keys (same as --format bibtex)")
	return cmd
}
