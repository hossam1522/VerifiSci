// Package cli implements the verifisci cobra commands.
package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/hossam1522/VerifiSci/pkg/models"
	"github.com/hossam1522/VerifiSci/pkg/sources"
	"github.com/spf13/cobra"
)

// Build metadata, set via -ldflags "-X github.com/hossam1522/VerifiSci/internal/cli.Version=...".
var (
	Version   = "v1.0.2"
	Commit    = "none"
	BuildDate = "unknown"
)

// Lookup functions; package vars so tests can run commands offline with fakes.
var (
	getPaper  = sources.GetPaperDetails
	searchAll = sources.SearchAll
	readPaper = sources.ReadPaper
)

// exitError makes Execute return code; msg (if any) is printed to stderr.
type exitError struct {
	code int
	msg  string
}

func (e *exitError) Error() string { return e.msg }

func fail(code int, format string, a ...any) error {
	return &exitError{code: code, msg: fmt.Sprintf(format, a...)}
}

// lookupExitCode maps a failed paper lookup to exit 1 (definitive not-found) or 2 (lookup
// failed: proves nothing).
func lookupExitCode(err error) int {
	if err == nil || errors.Is(err, models.ErrNotFound) {
		return 1
	}
	return 2
}

// app holds per-invocation state shared by the commands.
type app struct {
	semanticKey string
}

// backend implements mcp.Backend through the injectable lookup functions.
type backend struct{ key string }

func (b backend) Search(query string, limit int, yearFrom, yearTo, sortOrder string, sourcesList []string) (*models.SearchResult, error) {
	return searchAll(query, limit, yearFrom, yearTo, sortOrder, sourcesList, b.key)
}

func (b backend) GetPaper(identifier, idType string) (*models.Paper, error) {
	return getPaper(identifier, idType, b.key)
}

func (b backend) ReadPaper(identifier, idType string, maxChars int, includeFullText bool) (*models.ReadResult, error) {
	return readPaper(identifier, idType, maxChars, includeFullText, b.key)
}

func (b backend) HasSemanticKey() bool { return b.key != "" }

func newRootCmd() *cobra.Command {
	a := &app{}
	root := &cobra.Command{
		Use:     "verifisci",
		Short:   "VerifiSci - Academic paper search, reading, citation, and verification tool for LLM agents",
		Version: fmt.Sprintf("%s (commit: %s, built: %s)", Version, Commit, BuildDate),
		Long: `VerifiSci is a CLI and MCP tool for searching, reading, citing, and verifying academic papers.
Designed for LLM agents and researchers to work with real, verifiable references.

Sources: OpenAlex, Crossref, arXiv, Semantic Scholar
Run 'verifisci mcp' for the MCP stdio server.`,
		SilenceErrors: true,
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			cmd.SilenceUsage = true // usage only for flag/argument errors
			if a.semanticKey == "" {
				// Read here, not as the flag default, so the key never appears in help/usage.
				a.semanticKey = os.Getenv("SEMANTIC_SCHOLAR_API_KEY")
			}
			return nil
		},
	}
	root.PersistentFlags().StringVar(&a.semanticKey, "semantic-key", "", "Semantic Scholar API key (default: $SEMANTIC_SCHOLAR_API_KEY)")
	root.AddCommand(a.searchCmd(), a.getCmd(), a.readCmd(), a.citeCmd(), a.verifyCmd(), a.mcpCmd(), versionCmd())
	return root
}

// Execute runs the CLI with args and returns the process exit code.
func Execute(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	root := newRootCmd()
	if args == nil {
		args = []string{}
	}
	root.SetArgs(args)
	root.SetIn(stdin)
	root.SetOut(stdout)
	root.SetErr(stderr)
	err := root.Execute()
	if err == nil {
		return 0
	}
	var ee *exitError
	if errors.As(err, &ee) {
		if ee.msg != "" {
			fmt.Fprintln(stderr, "Error: "+ee.msg)
		}
		return ee.code
	}
	fmt.Fprintf(stderr, "Error: %v\n", err)
	return 1
}

func versionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the version of VerifiSci",
		Args:  cobra.NoArgs,
		Run: func(cmd *cobra.Command, args []string) {
			fmt.Fprintf(cmd.OutOrStdout(), "verifisci %s (commit: %s, built: %s)\n", Version, Commit, BuildDate)
		},
	}
}

// pickFormat returns the one output format chosen by --format and/or shortcut flags
// (pass "" for unset ones), def when none; unknown or conflicting choices are errors.
func pickFormat(def string, allowed []string, chosen ...string) (string, error) {
	got := ""
	for _, c := range chosen {
		if c == "" {
			continue
		}
		c = strings.ToLower(c)
		if !slices.Contains(allowed, c) {
			return "", fail(1, "unsupported format %q (expected %s)", c, strings.Join(allowed, ", "))
		}
		if got != "" && got != c {
			return "", fail(1, "conflicting output formats %q and %q", got, c)
		}
		got = c
	}
	if got == "" {
		got = def
	}
	return got, nil
}

func flagIf(set bool, name string) string {
	if set {
		return name
	}
	return ""
}

// clip cuts s to n runes, appending suffix when it was cut.
func clip(s string, n int, suffix string) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n]) + suffix
}

func requireIdentifier(id string) error {
	if strings.TrimSpace(id) == "" {
		return fail(1, "identifier must not be empty")
	}
	return nil
}
