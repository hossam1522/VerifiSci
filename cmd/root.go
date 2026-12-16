package cmd

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"
)

var (
	Version   = "v1.0.0"
	Commit    = "none"
	BuildDate = "unknown"

	semanticKeyFlag string
)

var rootCmd = &cobra.Command{
	Use:     "verifisci",
	Short:   "VerifiSci - Academic paper search, reading, citation, and verification tool for LLM agents",
	Version: fmt.Sprintf("%s (commit: %s, built: %s)", Version, Commit, BuildDate),
	Long: `VerifiSci is a CLI and MCP tool for searching, reading, citing, and verifying academic papers.
Designed for LLM agents and researchers to work with real, verifiable references.

Sources: OpenAlex, Crossref, arXiv, Semantic Scholar
Run 'verifisci mcp' for the MCP stdio server.`,
}

func Execute() {
	if err := rootCmd.Execute(); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

func init() {
	rootCmd.PersistentFlags().StringVar(&semanticKeyFlag, "semantic-key", os.Getenv("SEMANTIC_SCHOLAR_API_KEY"), "Semantic Scholar API key (or SEMANTIC_SCHOLAR_API_KEY env)")
}
