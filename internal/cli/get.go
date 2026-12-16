package cli

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/hossam1522/VerifiSci/pkg/format"
	"github.com/hossam1522/VerifiSci/pkg/mcp"
	"github.com/hossam1522/VerifiSci/pkg/models"
	"github.com/hossam1522/VerifiSci/pkg/sources"
	"github.com/spf13/cobra"
)

const lookupExitHelp = `Exit codes:
  0  success
  1  invalid arguments, or a paper definitively not found
  2  lookup failed (network error, rate limit, missing API key): proves nothing`

func (a *app) getCmd() *cobra.Command {
	var (
		idType                   string
		asJSON, asText, asBibTeX bool
	)
	cmd := &cobra.Command{
		Use:   "get <identifier>",
		Short: "Get full details of a paper",
		Long:  "Get full details of a paper.\n\n" + lookupExitHelp,
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := args[0]
			if err := requireIdentifier(id); err != nil {
				return err
			}
			typ, err := sources.NormalizeIDType(idType)
			if err != nil {
				return fail(1, "%v", err)
			}
			outFmt, err := pickFormat("json", []string{"json", "text", "bibtex"},
				flagIf(asJSON, "json"), flagIf(asText, "text"), flagIf(asBibTeX, "bibtex"))
			if err != nil {
				return err
			}

			paper, err := getPaper(id, typ, a.semanticKey)
			if err != nil || paper == nil {
				return fail(lookupExitCode(err), "%s", mcp.LookupError(typ, id, err))
			}

			out := cmd.OutOrStdout()
			switch outFmt {
			case "bibtex":
				fmt.Fprintln(out, format.BibTeX(*paper))
			case "text":
				fmt.Fprintf(out, "Title: %s\n", paper.Title)
				fmt.Fprintf(out, "Authors: %s\n", strings.Join(paper.Authors, ", "))
				fmt.Fprintf(out, "Year: %s | Citations: %d\n", paper.Year, paper.Citations)
				for _, f := range [][2]string{{"DOI", paper.DOI}, {"URL", paper.URL}, {"Journal", paper.Journal}} {
					if f[1] != "" {
						fmt.Fprintf(out, "%s: %s\n", f[0], f[1])
					}
				}
				if paper.Abstract != "" {
					fmt.Fprintf(out, "Abstract: %s\n", clip(paper.Abstract, 500, "..."))
				}
			default:
				b, err := json.MarshalIndent(paper, "", "  ")
				if err != nil {
					return fail(1, "serializing JSON: %v", err)
				}
				fmt.Fprintln(out, string(b))
			}
			return nil
		},
	}
	cmd.Flags().StringVarP(&idType, "type", "t", "DOI", "Identifier type, case-insensitive (DOI, ARXIV, URL, PMID, CORPUSID)")
	cmd.Flags().BoolVarP(&asJSON, "json", "j", false, "Output as JSON (default)")
	cmd.Flags().BoolVar(&asText, "text", false, "Output as readable text")
	cmd.Flags().BoolVarP(&asBibTeX, "bibtex", "b", false, "Output as BibTeX")
	return cmd
}

func (a *app) citeCmd() *cobra.Command {
	var idType, style string
	cmd := &cobra.Command{
		Use:   "cite <identifier>...",
		Short: "Generate citations for one or more papers",
		Long: `Generate citations for one or more papers (all of the same --type) in one --format.
BibTeX output gets unique cite keys. Identifiers that cannot be cited are reported on
stderr; the others are still printed.

` + lookupExitHelp + `
With several identifiers, 1 wins over 2.`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			for _, id := range args {
				if err := requireIdentifier(id); err != nil {
					return err
				}
			}
			typ, err := sources.NormalizeIDType(idType)
			if err != nil {
				return fail(1, "%v", err)
			}
			if _, err := format.Citations(nil, style); err != nil {
				return fail(1, "%v", err)
			}

			var papers []models.Paper
			code := 0
			for _, id := range args {
				paper, err := getPaper(id, typ, a.semanticKey)
				if err != nil || paper == nil {
					fmt.Fprintln(cmd.ErrOrStderr(), "Error: "+mcp.LookupError(typ, id, err))
					if c := lookupExitCode(err); code == 0 || c == 1 {
						code = c
					}
					continue
				}
				papers = append(papers, *paper)
			}
			if len(papers) > 0 {
				text, _ := format.Citations(papers, style)
				fmt.Fprintln(cmd.OutOrStdout(), text)
			}
			if code != 0 {
				return &exitError{code: code}
			}
			return nil
		},
	}
	cmd.Flags().StringVarP(&idType, "type", "t", "DOI", "Identifier type, case-insensitive (DOI, ARXIV, URL, PMID, CORPUSID)")
	cmd.Flags().StringVarP(&style, "format", "f", "bibtex", "Citation format (bibtex, apa, mla)")
	return cmd
}
