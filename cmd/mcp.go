package cmd

import (
	"fmt"
	"os"

	"github.com/hossam1522/VerifiSci/pkg/mcp"
	"github.com/spf13/cobra"
)

var mcpCmd = &cobra.Command{
	Use:   "mcp",
	Short: "Run VerifiSci as an MCP stdio server",
	Long: `Start a Model Context Protocol (MCP 2024-11-05) server over stdin/stdout.

All protocol JSON-RPC messages are exchanged over stdin/stdout, and diagnostics
are written strictly to stderr. Exposes search_papers, get_paper, read_paper,
cite_paper, and verify_citations.`,
	Args: cobra.NoArgs,
	Run: func(cmd *cobra.Command, args []string) {
		backend := mcp.NewDefaultBackend(semanticKeyFlag)
		srv := mcp.NewServer(backend, Version, os.Stdin, os.Stdout, os.Stderr)
		if err := srv.Serve(); err != nil {
			fmt.Fprintf(os.Stderr, "MCP server error: %v\n", err)
			os.Exit(1)
		}
	},
}

func init() {
	rootCmd.AddCommand(mcpCmd)
}
