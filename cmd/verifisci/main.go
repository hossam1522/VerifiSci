// Command verifisci is the VerifiSci CLI and MCP stdio server.
package main

import (
	"os"

	"github.com/hossam1522/VerifiSci/internal/cli"
)

func main() {
	os.Exit(cli.Execute(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
