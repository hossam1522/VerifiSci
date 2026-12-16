package cmd

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/hossam1522/VerifiSci/pkg/models"
	"github.com/hossam1522/VerifiSci/pkg/sources"
	"github.com/hossam1522/VerifiSci/pkg/verify"
	"github.com/spf13/cobra"
)

var (
	verifyBib     string
	verifyDOIFile string
	verifyJSON    bool
	verifyText    bool
)

var verifyCmd = &cobra.Command{
	Use:   "verify [ref...]",
	Short: "Verify that paper references exist in academic databases",
	Long: `Verify whether paper references (DOIs, arXiv IDs, doi.org/arxiv.org URLs,
BibTeX entries, or a newline-delimited file of references) exist in academic
databases.

NOTE: This command verifies the EXISTENCE of a cited reference in academic
databases; it does NOT verify whether the paper supports a specific claim.

Exit codes:
  0  All references were found
  1  One or more references were not found (or invalid input/file error)`,
	Run: func(cmd *cobra.Command, args []string) {
		modeCount := 0
		if len(args) > 0 {
			modeCount++
		}
		if verifyBib != "" {
			modeCount++
		}
		if verifyDOIFile != "" {
			modeCount++
		}

		if modeCount == 0 {
			fmt.Fprintln(os.Stderr, "Error: provide one or more references, --bib <file>, or --doi-file <file>")
			os.Exit(1)
		}
		if modeCount > 1 {
			fmt.Fprintln(os.Stderr, "Error: positional references, --bib, and --doi-file are mutually exclusive")
			os.Exit(1)
		}

		getter := func(identifier, idType string) (*models.Paper, error) {
			return sources.GetPaperDetails(identifier, idType, semanticKeyFlag)
		}

		var report verify.Report

		switch {
		case verifyBib != "":
			data, err := os.ReadFile(verifyBib)
			if err != nil {
				fmt.Fprintf(os.Stderr, "Error reading BibTeX file %s: %v\n", verifyBib, err)
				os.Exit(1)
			}
			entries := verify.ParseBib(string(data))
			if len(entries) == 0 {
				fmt.Fprintf(os.Stderr, "Error: no BibTeX entries found in %s\n", verifyBib)
				os.Exit(1)
			}
			if len(entries) > verify.MaxBibEntries {
				fmt.Fprintf(os.Stderr, "Error: too many BibTeX entries (%d): maximum is %d\n", len(entries), verify.MaxBibEntries)
				os.Exit(1)
			}
			report = verify.VerifyBibEntries(entries, getter)

		case verifyDOIFile != "":
			data, err := os.ReadFile(verifyDOIFile)
			if err != nil {
				fmt.Fprintf(os.Stderr, "Error reading reference file %s: %v\n", verifyDOIFile, err)
				os.Exit(1)
			}
			refs := verify.ParseDOIFile(string(data))
			if len(refs) == 0 {
				fmt.Fprintf(os.Stderr, "Error: no references found in %s\n", verifyDOIFile)
				os.Exit(1)
			}
			if len(refs) > verify.MaxRefs {
				fmt.Fprintf(os.Stderr, "Error: too many references (%d): maximum is %d for --doi-file (use --bib for up to %d)\n", len(refs), verify.MaxRefs, verify.MaxBibEntries)
				os.Exit(1)
			}
			report = verify.VerifyRefs(refs, getter)

		default:
			if len(args) > verify.MaxRefs {
				fmt.Fprintf(os.Stderr, "Error: too many references (%d): maximum is %d positional references (use --bib for up to %d)\n", len(args), verify.MaxRefs, verify.MaxBibEntries)
				os.Exit(1)
			}
			report = verify.VerifyRefs(args, getter)
		}

		if verifyText {
			for _, r := range report.Results {
				fmt.Println(verify.FormatResultLine(r))
			}
		} else {
			out, err := json.MarshalIndent(report, "", "  ")
			if err != nil {
				fmt.Fprintf(os.Stderr, "Error serializing JSON: %v\n", err)
				os.Exit(1)
			}
			fmt.Println(string(out))
		}

		if report.NotFound > 0 {
			os.Exit(1)
		}
	},
}

func init() {
	verifyCmd.Flags().StringVar(&verifyBib, "bib", "", "Verify entries from a BibTeX (.bib) file (max 200)")
	verifyCmd.Flags().StringVar(&verifyDOIFile, "doi-file", "", "Verify references from a text file, one per line (max 25)")
	verifyCmd.Flags().BoolVarP(&verifyJSON, "json", "j", false, "Output as JSON (default)")
	verifyCmd.Flags().BoolVar(&verifyText, "text", false, "Output one human-readable line per reference")
	rootCmd.AddCommand(verifyCmd)
}
