package cli

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/hossam1522/VerifiSci/pkg/mcp"
	"github.com/hossam1522/VerifiSci/pkg/sources"
	"github.com/spf13/cobra"
)

func (a *app) readCmd() *cobra.Command {
	var (
		idType                                             string
		maxChars                                           int
		noFullText, summary, abstractOnly, conclusionsOnly bool
		asJSON, asText                                     bool
	)
	cmd := &cobra.Command{
		Use:   "read <identifier>",
		Short: "Read paper content: metadata, abstract, conclusions, full text",
		Long: `Read paper content: metadata, abstract, conclusions and (open-access PDF) full text.
JSON output is identical to the MCP read_paper tool: full text is cut at --max-chars
characters with a truncation note.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := args[0]
			if err := requireIdentifier(id); err != nil {
				return err
			}
			typ, err := sources.NormalizeIDType(idType)
			if err != nil {
				return fail(1, "%v", err)
			}
			if maxChars < -1 {
				return fail(1, "invalid --max-chars %d: must be -1 (unlimited), 0 (omit full text) or positive", maxChars)
			}
			outFmt, err := pickFormat("json", []string{"json", "text"}, flagIf(asJSON, "json"), flagIf(asText, "text"))
			if err != nil {
				return err
			}

			result, err := mcp.ReadPaper(backend{a.semanticKey}, id, typ, maxChars, noFullText || summary, abstractOnly, conclusionsOnly)
			if err != nil {
				return fail(1, "reading paper: %v", err)
			}

			out := cmd.OutOrStdout()
			if outFmt == "json" {
				b, err := json.MarshalIndent(result, "", "  ")
				if err != nil {
					return fail(1, "serializing JSON: %v", err)
				}
				fmt.Fprintln(out, string(b))
				return nil
			}

			rule := strings.Repeat("=", 70)
			fmt.Fprintln(out, rule)
			if md := result.Metadata; md != nil {
				fmt.Fprintf(out, "TITLE: %s\n", md.Title)
				fmt.Fprintf(out, "AUTHORS: %s\n", strings.Join(md.Authors, ", "))
				fmt.Fprintf(out, "YEAR: %s | CITATIONS: %d\n", md.Year, md.Citations)
				fmt.Fprintf(out, "DOI: %s\n", md.DOI)
				fmt.Fprintf(out, "URL: %s\n", md.URL)
			} else {
				fmt.Fprintf(out, "IDENTIFIER: %s (%s)\n", result.Identifier, result.IDType)
			}
			fmt.Fprintln(out, rule)
			if result.Abstract != "" {
				fmt.Fprintf(out, "\n--- ABSTRACT ---\n%s\n", clip(result.Abstract, 2000, ""))
			}
			if result.Conclusions != "" {
				fmt.Fprintf(out, "\n--- CONCLUSIONS ---\n%s\n", result.Conclusions)
			}
			if result.FullText != "" {
				fmt.Fprintf(out, "\n--- FULL TEXT (source: %s) ---\n%s\n", result.SourceOfText, result.FullText)
			}
			if result.Error != nil {
				fmt.Fprintf(out, "\n[NOTE] %s\n", *result.Error)
			}
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVarP(&idType, "type", "t", "DOI", "Identifier type, case-insensitive (DOI, ARXIV, URL, PMID, CORPUSID)")
	f.IntVar(&maxChars, "max-chars", 20000, "Max characters of full text (-1 for unlimited, 0 to omit)")
	f.BoolVar(&noFullText, "no-full-text", false, "Only output metadata, abstract, and conclusions (omits full text)")
	f.BoolVar(&summary, "summary", false, "Alias for --no-full-text")
	f.BoolVar(&abstractOnly, "abstract-only", false, "Only output metadata and abstract")
	f.BoolVar(&conclusionsOnly, "conclusions-only", false, "Only output metadata and conclusions")
	f.BoolVarP(&asJSON, "json", "j", false, "Output as JSON (default)")
	f.BoolVar(&asText, "text", false, "Output as readable text")
	return cmd
}
