package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/hossam1522/VerifiSci/pkg/mcp"
	"github.com/hossam1522/VerifiSci/pkg/models"
	"github.com/hossam1522/VerifiSci/pkg/verify"
	"github.com/spf13/cobra"
)

func (a *app) verifyCmd() *cobra.Command {
	var (
		bibPath, doiFile                string
		asJSON, asText, checkMeta, lint bool
	)
	cmd := &cobra.Command{
		Use:   "verify [ref...]",
		Short: "Verify that paper references exist in academic databases",
		Long: `Verify whether paper references (DOIs, arXiv IDs, doi.org/arxiv.org URLs,
BibTeX entries, or a newline-delimited file of references) exist in academic
databases.

Positional references and --doi-file lines are checked for EXISTENCE ONLY unless
--check-metadata is given. With --check-metadata each reference may be
"id|title|year|first author" (empty parts skipped), e.g.
  verifisci verify --check-metadata "10.1038/nature14539|Deep learning|2015|LeCun"
and any supplied field that disagrees with the record is reported as "mismatch".
--bib always checks each entry's title, first author and year against the record.
--bib FILE --lint runs offline checks only (no network): duplicate keys/DOIs,
missing fields, malformed DOIs.

This command never verifies whether a paper supports a specific claim.

Status per reference: found, not_found, mismatch, unknown (lookup failed: network
error or rate limit; proves nothing), invalid (unparseable input).

Exit codes:
  0  every reference found (with --lint: no issues)
  1  any not_found, mismatch or invalid (with --lint: any issue); bad usage or file error
  2  nothing definitely wrong, but some lookups failed (status unknown)`,
		RunE: func(cmd *cobra.Command, args []string) error {
			outFmt, err := pickFormat("json", []string{"json", "text"}, flagIf(asJSON, "json"), flagIf(asText, "text"))
			if err != nil {
				return err
			}
			modes := 0
			for _, on := range []bool{len(args) > 0, bibPath != "", doiFile != ""} {
				if on {
					modes++
				}
			}
			switch {
			case modes == 0:
				return fail(1, "provide one or more references, --bib <file>, or --doi-file <file>")
			case modes > 1:
				return fail(1, "positional references, --bib, and --doi-file are mutually exclusive")
			case lint && bibPath == "":
				return fail(1, "--lint requires --bib <file>")
			}
			out, stderr := cmd.OutOrStdout(), cmd.ErrOrStderr()
			emit := func(v any, text string) error {
				if outFmt == "text" {
					fmt.Fprintln(out, text)
					return nil
				}
				b, err := json.MarshalIndent(v, "", "  ")
				if err != nil {
					return fail(1, "serializing JSON: %v", err)
				}
				fmt.Fprintln(out, string(b))
				return nil
			}

			if lint {
				data, err := os.ReadFile(bibPath)
				if err != nil {
					return fail(1, "reading BibTeX file %s: %v", bibPath, err)
				}
				r, err := mcp.LintBib(string(data))
				if err != nil {
					return fail(1, "%s: %v", bibPath, err)
				}
				if err := emit(r, mcp.FormatLint(r)); err != nil {
					return err
				}
				if len(r.Issues) > 0 {
					return &exitError{code: 1}
				}
				return nil
			}

			getter := func(identifier, idType string) (*models.Paper, error) {
				return getPaper(identifier, idType, a.semanticKey)
			}
			opts := verify.Options{CheckMetadata: checkMeta}
			var report verify.Report
			switch {
			case bibPath != "":
				data, err := os.ReadFile(bibPath)
				if err != nil {
					return fail(1, "reading BibTeX file %s: %v", bibPath, err)
				}
				entries, warnings := verify.ParseBibChecked(string(data))
				if len(entries) == 0 {
					return fail(1, "no BibTeX entries found in %s", bibPath)
				}
				if len(entries) > verify.MaxBibEntries {
					return fail(1, "too many BibTeX entries (%d): maximum is %d", len(entries), verify.MaxBibEntries)
				}
				report = verify.VerifyBibEntries(entries, getter)
				report.Warnings = append(report.Warnings, warnings...)

			case doiFile != "":
				data, err := os.ReadFile(doiFile)
				if err != nil {
					return fail(1, "reading reference file %s: %v", doiFile, err)
				}
				refs := verify.ParseDOIFile(string(data))
				if len(refs) == 0 {
					return fail(1, "no references found in %s", doiFile)
				}
				if len(refs) > verify.MaxRefs {
					return fail(1, "too many references (%d): maximum is %d for --doi-file (use --bib for up to %d)", len(refs), verify.MaxRefs, verify.MaxBibEntries)
				}
				report = verify.VerifyRefsWithOptions(refs, getter, opts)

			default:
				if len(args) > verify.MaxRefs {
					return fail(1, "too many references (%d): maximum is %d positional references (use --bib for up to %d)", len(args), verify.MaxRefs, verify.MaxBibEntries)
				}
				report = verify.VerifyRefsWithOptions(args, getter, opts)
			}

			lines := make([]string, len(report.Results))
			for i, r := range report.Results {
				lines[i] = verify.FormatResultLine(r)
			}
			if outFmt == "text" {
				for _, w := range report.Warnings {
					fmt.Fprintln(stderr, "Warning: "+w)
				}
			}
			if err := emit(report, strings.Join(lines, "\n")); err != nil {
				return err
			}
			if report.Unknown > 0 {
				fmt.Fprintf(stderr, "Warning: %d reference(s) could not be checked (lookup failed, status \"unknown\"); retry later\n", report.Unknown)
			}
			if code := verify.ExitCode(report); code != 0 {
				return &exitError{code: code}
			}
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVar(&bibPath, "bib", "", "Verify entries from a BibTeX (.bib) file, checking title/author/year (max 200)")
	f.StringVar(&doiFile, "doi-file", "", "Verify references from a text file, one per line (max 25)")
	f.BoolVar(&checkMeta, "check-metadata", false, `Check metadata of positional/--doi-file refs given as "id|title|year|first author"`)
	f.BoolVar(&lint, "lint", false, "With --bib: offline lint only (no network); exit 1 if any issue")
	f.BoolVarP(&asJSON, "json", "j", false, "Output as JSON (default)")
	f.BoolVar(&asText, "text", false, "Output human-readable lines")
	return cmd
}
