package cli

import (
	"github.com/hossam1522/VerifiSci/pkg/mcp"
	"github.com/spf13/cobra"
)

func (a *app) mcpCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "mcp",
		Short: "Run VerifiSci as an MCP stdio server",
		Long: `Start a Model Context Protocol server over stdin/stdout.

Protocol version is negotiated: clients requesting ` + mcp.ProtocolVersion + ` or later get it (with
structuredContent and outputSchema); older clients get ` + mcp.LegacyProtocolVersion + ` (text content only).
JSON-RPC messages use stdout only; diagnostics go to stderr. Exposes search_papers,
get_paper, read_paper, cite_paper, verify_citations and lint_bib.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			srv := mcp.NewServer(backend{a.semanticKey}, Version, cmd.InOrStdin(), cmd.OutOrStdout(), cmd.ErrOrStderr())
			if err := srv.Serve(); err != nil {
				return fail(1, "MCP server error: %v", err)
			}
			return nil
		},
	}
}
