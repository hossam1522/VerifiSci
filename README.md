# VerifiSci

Fast, standalone Go CLI and MCP server for searching, reading, citing, and verifying academic papers. Built with zero external runtime dependencies. Designed for LLM agents and researchers to work with real, verifiable academic references.

Supported sources are **OpenAlex**, **Crossref**, **arXiv**, and **Semantic Scholar**. Google Scholar is **not** supported.

## Installation

### Option 1: Quick Install (Recommended)

Automatically detects your OS (Linux, macOS) and architecture (x86_64, ARM64), downloads the latest release, and installs it:

```bash
curl -fsSL https://raw.githubusercontent.com/hossam1522/VerifiSci/main/install.sh | bash
```

Or if you prefer a standalone shell command without downloading a script:

```bash
OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
ARCH="$(uname -m | sed -e 's/x86_64/amd64/' -e 's/aarch64/arm64/')"
VERSION="$(curl -sSLI -o /dev/null -w '%{url_effective}' https://github.com/hossam1522/VerifiSci/releases/latest | grep -oE '[^/]+$')"
curl -sSL "https://github.com/hossam1522/VerifiSci/releases/download/${VERSION}/verifisci-${VERSION}-${OS}-${ARCH}.tar.gz" | tar -xz
sudo mv "verifisci-${OS}-${ARCH}" /usr/local/bin/verifisci
```

### Option 2: Manual Download

Download the archive matching your platform from [GitHub Releases](https://github.com/hossam1522/VerifiSci/releases):

| Platform | Architecture | Archive |
|---|---|---|
| **Linux** | x86_64 (`amd64`) | `verifisci-v1.0.1-linux-amd64.tar.gz` |
| **Linux** | ARM64 (`arm64`, `aarch64`) | `verifisci-v1.0.1-linux-arm64.tar.gz` |
| **macOS** | Apple Silicon (`arm64`, M1–M4) | `verifisci-v1.0.1-darwin-arm64.tar.gz` |
| **macOS** | Intel (`amd64`, x86_64) | `verifisci-v1.0.1-darwin-amd64.tar.gz` |
| **Windows** | x86_64 (`amd64`) | `verifisci-v1.0.1-windows-amd64.zip` |

> Release asset filenames include the release tag (e.g. `v1.0.1`). Update the tag below if a newer release is published. Unversioned copies (e.g. `verifisci-linux-amd64.tar.gz`) are also published for convenience.

```bash
# Linux (x86_64)
curl -sSL https://github.com/hossam1522/VerifiSci/releases/latest/download/verifisci-v1.0.1-linux-amd64.tar.gz | tar -xz
sudo mv verifisci-linux-amd64 /usr/local/bin/verifisci

# Linux (arm64)
curl -sSL https://github.com/hossam1522/VerifiSci/releases/latest/download/verifisci-v1.0.1-linux-arm64.tar.gz | tar -xz
sudo mv verifisci-linux-arm64 /usr/local/bin/verifisci

# macOS (Intel / amd64)
curl -sSL https://github.com/hossam1522/VerifiSci/releases/latest/download/verifisci-v1.0.1-darwin-amd64.tar.gz | tar -xz
sudo mv verifisci-darwin-amd64 /usr/local/bin/verifisci

# macOS (Apple Silicon M1-M4 / arm64)
curl -sSL https://github.com/hossam1522/VerifiSci/releases/latest/download/verifisci-v1.0.1-darwin-arm64.tar.gz | tar -xz
sudo mv verifisci-darwin-arm64 /usr/local/bin/verifisci
```

On Windows (`amd64`), download `verifisci-v1.0.1-windows-amd64.zip`, extract `verifisci-windows-amd64.exe`, and place it on your `PATH` as `verifisci.exe`.

Extract and place the binary into a directory in your `PATH` (e.g. `/usr/local/bin/verifisci`).

### Option 3: Using `go install`
```bash
go install github.com/hossam1522/VerifiSci@latest
```

### Option 4: Build from Source
```bash
git clone https://github.com/hossam1522/VerifiSci.git
cd VerifiSci
make build
# Binary is built at ./bin/verifisci
```

## Quick Start

```bash
# Search papers (JSON output by default for LLMs)
verifisci search "graph neural networks" --limit 5

# Human-readable output
verifisci search "transformer architecture" --text

# Verify that references exist in academic databases
verifisci verify 10.1038/nature14539 1706.03762
```

## MCP Server

VerifiSci includes a built-in Model Context Protocol (MCP `2024-11-05`) stdio server (`verifisci mcp`). All protocol messages are sent over stdin/stdout and diagnostics are written to stderr.

Add VerifiSci to your MCP client configuration (Claude Desktop, Cursor, Claude Code, etc.):

```json
{
  "mcpServers": {
    "verifisci": {
      "command": "verifisci",
      "args": ["mcp"]
    }
  }
}
```

To enable Semantic Scholar in MCP mode, pass `"env": {"SEMANTIC_SCHOLAR_API_KEY": "your_key"}` or `"args": ["mcp", "--semantic-key", "your_key"]`.

### Exposed MCP Tools

| Tool | Required Args | Optional Args | Description |
|------|---------------|---------------|-------------|
| `search_papers` | `query` | `limit` (10), `source` (`openalex`/`crossref`/`arxiv`/`semantic`/`all`), `year_from`, `year_to`, `sort` (`relevance`/`citations`/`date`) | Search papers across academic databases (`all` includes `semantic` only when a key is set) |
| `get_paper` | `identifier` | `type` (`DOI`/`ARXIV`/`URL`/`PMID`/`CORPUSID`, default `DOI`) | Fetch full bibliographic metadata for a paper |
| `read_paper` | `identifier` | `type` (`DOI`), `max_chars` (20000), `include_full_text` (`true`), `abstract_only` (`false`), `conclusions_only` (`false`) | Read metadata, abstract, conclusions, and open-access PDF text |
| `cite_paper` | `identifier` | `type` (`DOI`), `format` (`bibtex`/`apa`/`mla`, default `bibtex`) | Format a citation from verified paper metadata |
| `verify_citations` | `references` | — (array of strings, max 25) | Check existence of DOIs, arXiv IDs, or URLs; returns per-reference status |

## Agent Skill

See [SKILL.md](SKILL.md) for the ready-to-use agent skill file covering triggers, MCP-first and CLI workflows, and citation guardrails.

## Commands

### `search` — Find academic papers

```bash
# Basic search (default source: openalex, no API key needed)
verifisci search "your query here" --limit 10

# Search all free sources (adds semantic automatically if SEMANTIC_SCHOLAR_API_KEY / --semantic-key is set)
verifisci search "attention mechanism" --source all --limit 15

# Filter by year
verifisci search "large language models" --year-from 2020 --year-to 2024

# Sort by citations (most cited first)
verifisci search "reinforcement learning" --sort citations

# Search arXiv preprints only
verifisci search "diffusion models" --source arxiv

# Human-readable output (instead of JSON)
verifisci search "transformer architecture" --text

# BibTeX output for all results
verifisci search "graph neural networks" --bibtex
```

**Options:**

| Flag | Values | Default | Description |
|------|--------|---------|-------------|
| `--source`, `-s` | `openalex`, `crossref`, `arxiv`, `semantic`, `all` | `openalex` | Data source |
| `--limit`, `-n` | integer | `10` | Max results |
| `--year-from` | YYYY | — | Filter from year |
| `--year-to` | YYYY | — | Filter to year |
| `--sort` | `relevance`, `citations`, `date` | `relevance` | Sort order |
| `--text`, `-t` | flag | — | Human-readable output |
| `--bibtex`, `-b` | flag | — | BibTeX-formatted output |
| `--json`, `-j` | flag | — | JSON output (default) |
| `--semantic-key` | string | — | Semantic Scholar API key (global persistent flag) |

### `get` — Get full paper details

```bash
# JSON output (default)
verifisci get 10.1038/nature14539

# Human-readable
verifisci get 10.1038/nature14539 --text

# BibTeX for a specific paper
verifisci get 10.1038/nature14539 --bibtex
```

### `read` — Read paper content (abstract, conclusions, full text)

Extracts what a paper actually says so an agent or researcher can cite it accurately without guessing from the title alone.

```bash
# Read an arXiv paper (gets metadata + abstract + full text + conclusions)
verifisci read https://arxiv.org/abs/1706.03762 --type URL

# Read by arXiv ID
verifisci read 1706.03762 --type ARXIV

# Read ONLY abstract and conclusions (ideal for LLM agents to save context tokens)
verifisci read 1706.03762 --type ARXIV --no-full-text --text

# Read only abstract or only conclusions
verifisci read 1706.03762 --type ARXIV --abstract-only --text
verifisci read 1706.03762 --type ARXIV --conclusions-only --text

# Read entire paper with unlimited characters
verifisci read 1706.03762 --type ARXIV --max-chars -1 --text

# Read a paper by DOI (gets metadata + abstract, plus PDF if open access)
verifisci read 10.1038/nature14539

# Control character limit of extracted text
verifisci read 1706.03762 --type ARXIV --max-chars 10000
```

**Options for `read`:**

| Flag | Description |
|------|-------------|
| `--no-full-text`, `--summary` | Omits the full text entirely. Only returns metadata, abstract, and conclusions (great for minimizing LLM context tokens). |
| `--abstract-only` | Only returns metadata and abstract. |
| `--conclusions-only` | Only returns metadata and conclusions. |
| `--max-chars N` | Maximum characters of full text (default: `20000`, `0` to omit, `-1` for unlimited). |
| `--text`, `-t` | Output in clean, readable text format. |
| `--json`, `-j` | Output as JSON (default). |

**Note on paywalled papers:** For papers behind paywalls (e.g., Nature, IEEE), `read` retrieves metadata and abstract when available, but cannot download paywalled PDFs. Open-access PDFs (such as arXiv) provide full text and extracted conclusions.

### `cite` — Generate citations from a paper identifier

```bash
# BibTeX (default)
verifisci cite 10.1038/nature14539

# APA format
verifisci cite 10.1038/nature14539 --format apa

# MLA format
verifisci cite 10.1038/nature14539 --format mla

# From arXiv ID
verifisci cite 1706.03762 --type ARXIV

# From URL
verifisci cite "https://arxiv.org/abs/1706.03762" --type URL
```

### `verify` — Verify citations

`verify` checks whether cited references **exist** in academic databases (via DOI, arXiv ID, or `doi.org`/`arxiv.org` URL lookup). **It verifies reference existence only — it does not verify whether a paper supports a specific claim.**

```bash
# Verify positional references (JSON output by default; max 25)
verifisci verify 10.1038/nature14539 1706.03762 https://arxiv.org/abs/1706.03762

# Human-readable one-line status per reference
verifisci verify 10.1038/nature14539 10.9999/fake.doi.example --text

# Verify entries in a BibTeX file (extracts doi / arXiv eprint / doi.org & arxiv.org URLs; max 200)
verifisci verify --bib references.bib --text

# Verify a newline-delimited list of DOIs/IDs (# comments and blank lines skipped; max 25)
verifisci verify --doi-file dois.txt
```

**Exit codes:**
- `0`: All references were found.
- `1`: One or more references were not found (full JSON or `--text` output is still printed to stdout before exiting), or input/file validation failed.

**Via MCP:** Use `verify_citations` with `{"references": ["10.1038/nature14539", "1706.03762"]}` (max 25). Each entry returns `{input, resolved_id, resolved_type, found, paper, error}`.

### `mcp` — Run MCP stdio server

```bash
verifisci mcp
# Or with Semantic Scholar enabled:
verifisci mcp --semantic-key YOUR_KEY
```

## JSON Output Format

The default JSON output for `search` includes all fields an LLM agent needs:

```json
{
  "query": "graph neural networks",
  "total_results": 5,
  "results": [
    {
      "title": "The Graph Neural Network Model",
      "authors": ["Franco Scarselli", "M. Gori", "Ah Chung Tsoi"],
      "year": "2008",
      "doi": "10.1109/tnn.2008.2005605",
      "url": "https://doi.org/10.1109/tnn.2008.2005605",
      "venue": "IEEE Transactions on Neural Networks",
      "journal": "IEEE Transactions on Neural Networks",
      "volume": "20",
      "issue": "1",
      "pages": "61-80",
      "publisher": "Institute of Electrical and Electronics Engineers",
      "citations": 9272,
      "abstract": "Many underlying relationships among data...",
      "source": "openalex",
      "pdf_url": "",
      "bibtex_key": "Scarselli2008the",
      "type": "article",
      "arxiv_id": ""
    }
  ],
  "sources_used": ["openalex"]
}
```

## Data Sources

Sources are **exactly** OpenAlex, Crossref, arXiv, and Semantic Scholar. Google Scholar is **not** supported.

### OpenAlex (default, recommended)
- **No API key required**
- Free and open index of academic works
- Strong general relevance and metadata coverage

### arXiv
- **No API key required**
- Preprints in physics, CS, math, statistics, and related fields
- Full-text PDFs available

### Crossref
- **No API key required**
- Official DOI registration agency metadata
- Useful for bibliographic details and BibTeX generation from DOIs

### Semantic Scholar
- **API key recommended** (free at [semanticscholar.org](https://www.semanticscholar.org/product/api#api-key-form)); without a key, Semantic Scholar searches/lookups are skipped.
- Set `export SEMANTIC_SCHOLAR_API_KEY=your_key_here` or pass `--semantic-key YOUR_KEY`.
- New Semantic Scholar API keys can take up to 24 hours to propagate to their auth backend.
- Upstream API behaviour: Semantic Scholar's `fields` parameter exposes `volume` and `pages` nested inside `journal` (`journal.volume`, `journal.pages`), not as top-level fields.

## Cache

Search and paper metadata responses are cached on disk as JSON files in `~/.cache/verifisci/`:
- **1 hour TTL:** OpenAlex search/paper, Crossref search/paper, arXiv search/paper, Semantic Scholar paper lookup
- **30 minute TTL:** Semantic Scholar search

Extracted PDFs are not cached in `~/.cache/verifisci/`. Clear the cache with:

```bash
rm -rf ~/.cache/verifisci
```

## Environment Variables

| Variable | Purpose |
|----------|---------|
| `SEMANTIC_SCHOLAR_API_KEY` | API key for Semantic Scholar |

## For LLM Agent Usage

Use VerifiSci via **MCP first** when your agent runtime supports MCP tools, or fall back to the **CLI** when running in a shell:

1. **Search:** Call `search_papers` (CLI: `verifisci search "topic" --limit 10`)
2. **Read (token-efficient):** Call `read_paper` with `include_full_text: false` first (CLI: `verifisci read ID --no-full-text --text`) to inspect abstract and conclusions before pulling full text
3. **Cite:** Call `cite_paper` (CLI: `verifisci cite ID --format bibtex`)
4. **Verify:** Call `verify_citations` (CLI: `verifisci verify ...` or `verifisci verify --bib refs.bib`) before finalizing any bibliography to confirm every cited reference exists

CLI fallback example:
```bash
# Search for references
verifisci search "transformer attention mechanism" --limit 5

# Read abstract and conclusions without full PDF text
verifisci read 1706.03762 --type ARXIV --no-full-text --text

# Generate the BibTeX citation
verifisci cite 1706.03762 --type ARXIV

# Generate the BibTeX citation for the paper
verifisci cite 1706.03762 --type ARXIV

# Verify all references exist before delivering the document
verifisci verify 1706.03762 10.1038/nature14539
```

## Notes

- OpenAlex is the default search source because it requires no API key and covers broad disciplines.
- `--source all` (and MCP `source: "all"`) queries `openalex`, `crossref`, and `arxiv` — plus `semantic` only when `SEMANTIC_SCHOLAR_API_KEY` or `--semantic-key` is provided — and interleaves/deduplicates results by DOI or normalized title.
- Google Scholar is not supported; there is no `google` source or `--proxy` flag.
