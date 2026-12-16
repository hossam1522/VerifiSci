# VerifiSci

Standalone Go CLI and MCP server for **searching, reading, citing and verifying academic papers**,
so LLM agents and researchers work with real, checkable references instead of remembered ones.

- Sources: **OpenAlex**, **Crossref**, **arXiv**, **Semantic Scholar** (optional API key). Google Scholar is **not** supported.
- `verify` checks that a reference **exists** (and, when asked, that its title / first author / year match the record).
  It never checks whether a paper **supports a claim**: read the paper for that.
- Single static binary; the only optional external tool is `pdftotext` (poppler-utils) for cleaner PDF text.

![VerifiSci catching a hallucinated citation](assets/demo.gif)

## Installation

### Quick install (Linux / macOS)

Detects OS and architecture, downloads the latest release, **verifies its SHA-256 against the release
`checksums.txt`** (aborts on mismatch) and installs to `/usr/local/bin` (falling back to `~/.local/bin` with a
`PATH` warning when piped without passwordless `sudo`):

```bash
curl -fsSL https://raw.githubusercontent.com/hossam1522/VerifiSci/main/install.sh | sh
```

Options: `VERSION=v1.2.3` pins a release, `INSTALL_DIR=$HOME/.local/bin` installs without sudo, e.g.
`curl -fsSL .../install.sh | INSTALL_DIR=$HOME/.local/bin sh`.

### Manual download

Every release publishes **unversioned** archives, so these `latest/download` links always point at the newest release:

| Platform | Architecture | Archive | Binary inside |
|---|---|---|---|
| Linux | x86_64 (`amd64`) | `verifisci-linux-amd64.tar.gz` | `verifisci-linux-amd64` |
| Linux | ARM64 (`arm64`, `aarch64`) | `verifisci-linux-arm64.tar.gz` | `verifisci-linux-arm64` |
| macOS | Apple Silicon (`arm64`) | `verifisci-darwin-arm64.tar.gz` | `verifisci-darwin-arm64` |
| macOS | Intel (`amd64`) | `verifisci-darwin-amd64.tar.gz` | `verifisci-darwin-amd64` |
| Windows | x86_64 (`amd64`) | `verifisci-windows-amd64.zip` | `verifisci-windows-amd64.exe` |

```bash
ASSET=verifisci-linux-amd64          # pick your row from the table
BASE=https://github.com/hossam1522/VerifiSci/releases/latest/download
curl -fsSLO "$BASE/$ASSET.tar.gz" && curl -fsSLO "$BASE/checksums.txt"
grep " $ASSET.tar.gz\$" checksums.txt | sha256sum -c -   # macOS: shasum -a 256 -c -
tar -xzf "$ASSET.tar.gz" && sudo mv "$ASSET" /usr/local/bin/verifisci
```

**Windows:** download `verifisci-windows-amd64.zip` from the
[latest release](https://github.com/hossam1522/VerifiSci/releases/latest), check it against `checksums.txt`
(`certutil -hashfile verifisci-windows-amd64.zip SHA256`), extract `verifisci-windows-amd64.exe`
and put it on your `PATH` as `verifisci.exe`. (`install.sh` does not support Windows.)

Versioned copies (`verifisci-<tag>-<os>-<arch>.tar.gz` / `.zip`) are attached to each release too.

### `go install` (Go 1.24+)

```bash
go install github.com/hossam1522/VerifiSci/cmd/verifisci@latest   # installs a binary named "verifisci"
```

### From source

```bash
git clone https://github.com/hossam1522/VerifiSci.git && cd VerifiSci
make build        # -> ./bin/verifisci   (make test, make lint also available)
```

### Recommended: poppler-utils

When `pdftotext` is on `PATH` it is used for PDF text extraction (cleaner text, correct word spacing).
Without it a pure-Go fallback is used, which works but produces rougher text.

```bash
sudo apt install poppler-utils    # Debian/Ubuntu
brew install poppler              # macOS
```

## Quick start

```bash
verifisci search "graph neural networks" --limit 5 --text
verifisci read 1706.03762 --summary --text            # metadata + abstract + conclusions
verifisci cite 10.1038/nature14539 1706.03762          # combined BibTeX, unique keys
verifisci verify --bib references.bib --text           # existence + title/author/year
```

## Commands

Identifiers: DOIs (`10.1038/nature14539`, `doi:...`, `https://doi.org/...`), arXiv IDs (`1706.03762`,
`arXiv:1706.03762v2`, `hep-th/9901001`, `https://arxiv.org/abs/...`) are auto-detected. Other types use
`--type` (case-insensitive): `DOI` (default), `ARXIV`, `URL`, `PMID`, `CORPUSID`.

| Type | Resolved via | Needs Semantic Scholar key? |
|---|---|---|
| DOI | OpenAlex, Crossref (+ Semantic Scholar if key set) | no |
| ARXIV | arXiv API | no |
| PMID | OpenAlex `pmid:` lookup (+ Semantic Scholar if key set) | no |
| CORPUSID | Semantic Scholar | **yes**: without a key the lookup fails with a clear "requires a Semantic Scholar API key" error (exit 2), never a fake result |
| URL | doi.org / arxiv.org URLs become DOI / ARXIV; any other URL needs Semantic Scholar | **yes** for other URLs |

The returned record must match the requested identifier (DOI compared case-insensitively); otherwise it is
treated as not found, so `10.1038/nature14539#junk` does **not** verify.

### `search`

```bash
verifisci search "attention mechanism" --source all --limit 15
verifisci search "large language models" --year-from 2020 --year-to 2024 --sort citations
verifisci search "diffusion models" --source arxiv --text
verifisci search "graph neural networks" --format bibtex      # or -b: BibTeX for all results, unique keys
```

| Flag | Values | Default |
|---|---|---|
| `--source`, `-s` | `openalex`, `crossref`, `arxiv`, `semantic`, `all` | `openalex` |
| `--limit`, `-n` | 1–50 | `10` |
| `--year-from`, `--year-to` | `YYYY` (from ≤ to) | — |
| `--sort` | `relevance`, `citations`, `date` | `relevance` |
| `--format`, `-f` | `json`, `text`, `bibtex` (shortcuts `-j`, `-t`, `-b`; conflicting choices are an error) | `json` |

`all` = openalex + crossref + arxiv, plus semantic when a key is configured; results are interleaved and
deduplicated by DOI / normalized title. arXiv honours year filters (submission date) and `sort date`; it has no
citation counts, so `sort citations` is reported as a per-source note in `errors`. arXiv results are enriched
with DOI/citations for at most the first 10 hits (4 concurrent, 8 s budget each); enrichment only accepts an
exact identifier match or an exact normalized title plus matching author or year.

**Errors vs empty results:** a source that fails (network error, HTTP 429/5xx, missing key) is listed in the
additive JSON field `errors: [{source, error}]` and as a `Warning:` on stderr. `results` is always an array (`[]`, never `null`).

| Exit | Meaning |
|---|---|
| 0 | search ran (zero results is a real "nothing matched"; some sources may have failed, see `errors`) |
| 1 | invalid arguments |
| 2 | **every** requested source failed: zero results prove nothing |

### `get`

```bash
verifisci get 10.1038/nature14539                 # JSON
verifisci get 10.1038/nature14539 --text
verifisci get 1706.03762 --bibtex
verifisci get 26017442 --type PMID
```

Exit 0 found; 1 bad arguments or **definitively not found**; 2 **lookup failed** (network, rate limit,
missing key): proves nothing, retry later. Empty identifiers are rejected (exit 1).

### `read`

```bash
verifisci read 1706.03762 --summary --text           # alias of --no-full-text: metadata, abstract, conclusions
verifisci read 1706.03762 --abstract-only --text
verifisci read 1706.03762 --conclusions-only --text
verifisci read 1706.03762 --max-chars 10000          # JSON; full text cut at 10000 characters
verifisci read 1706.03762 --max-chars -1 --text      # unlimited
verifisci read 10.1038/nature14539                   # metadata + abstract; PDF text only if open access
```

`--max-chars`: default `20000`, `0` omits full text, `-1` unlimited, anything below `-1` is an error.
Truncation is by characters (never splits UTF-8) and adds a note. The JSON is identical to the MCP `read_paper`
result. Metadata/PDF problems do not fail the command; they appear in the `error` field. PDFs: http(s) only,
max 30 MB, private/loopback addresses blocked, first 50 pages. Paywalled PDFs cannot be read.

### `cite`

```bash
verifisci cite 10.1038/nature14539                          # BibTeX (default)
verifisci cite 10.1038/nature14539 --format apa             # bibtex | apa | mla; anything else -> exit 1
verifisci cite 10.1038/nature14539 1706.03762 10.1109/tnn.2008.2005605 > refs.bib
```

Several identifiers (same `--type`) produce one combined output; BibTeX keys are made unique
(`LeCun2015deep`, `LeCun2015deepa`, ...). Identifiers that fail are reported on stderr while the others are still
printed; exit code as for `get` (with several failures, 1 wins over 2).

### `verify`

```bash
verifisci verify 10.1038/nature14539 1706.03762 https://arxiv.org/abs/1706.03762   # existence only (max 25)
verifisci verify --check-metadata "10.1038/nature14539|Deep learning|2015|LeCun"   # id|title|year|first author
verifisci verify --bib references.bib --text      # max 200 entries; title/author/year always checked
verifisci verify --bib references.bib --lint      # offline, no network
verifisci verify --doi-file dois.txt              # one ref per line; "# comments", "- " bullets, blank lines ok (max 25)
```

- **Positional refs and `--doi-file` lines are existence-only** unless `--check-metadata` is given. With it, each ref
  is `id|title|year|first author`; empty parts are skipped (`"10.1038/nature14539||2015"` checks only the year).
- **`--bib`** reads `doi`, `eprint`/arXiv, or doi.org/arxiv.org `url` fields (BibTeX escapes like `\_` and wrappers
  like `\url{}` / `doi:` are handled) and compares the entry's title, first-author surname and year with the record.
  A broken entry (unbalanced braces) is reported as `invalid` and parsing resyncs at the next `@type{`, so later
  entries are still checked.
- **`--bib FILE --lint`** makes no network calls: parse errors, duplicate keys, duplicate DOIs, missing
  title/author/year, malformed DOIs, same title+year under different DOIs. Exit 1 if any issue (pre-commit friendly).
- `--json` (default) and `--text` are mutually exclusive.

Per-reference `status`:

| status | meaning | `found` |
|---|---|---|
| `found` | exists (and supplied metadata matches) | true |
| `not_found` | authoritative sources definitively have no such record | false |
| `mismatch` | exists, but title / first author / year differ; see `mismatches: [{field, expected, got}]` | false |
| `unknown` | lookup **failed** (network, 429/5xx, missing key): proves nothing, retry | false |
| `invalid` | unusable input (broken BibTeX entry, entry with no DOI/arXiv/URL, empty ref) | false |

| Exit | Meaning |
|---|---|
| 0 | every reference `found` (with `--lint`: no issues) |
| 1 | any `not_found`, `mismatch` or `invalid` (with `--lint`: any issue); bad usage or unreadable file |
| 2 | nothing definitely wrong, but some lookups failed (`unknown`) |

JSON report: `{total, found, not_found, unknown, mismatch, invalid, results: [{input, resolved_id, resolved_type,
found, status, paper, error, mismatches}], warnings}`. Full report is printed before a non-zero exit.

## MCP server

`verifisci mcp` runs a Model Context Protocol server over stdio (stdout carries only JSON-RPC; diagnostics go to stderr).

```json
{
  "mcpServers": {
    "verifisci": {
      "command": "verifisci",
      "args": ["mcp"],
      "env": { "SEMANTIC_SCHOLAR_API_KEY": "your_key" }
    }
  }
}
```

Pass the Semantic Scholar key through `env`, **never in `args`** (arguments are visible in process listings and
client logs). The key is optional.

**Registry / bundle:** this server is published to the [MCP Registry](https://registry.modelcontextprotocol.io/)
as `io.github.hossam1522/verifisci` (see `server.json`). The `verifisci.mcpb` bundle attached to each GitHub
release is a self-contained MCPB package: download it, point any MCPB-aware client at it, no Go toolchain or
PATH setup needed. The binary inside is the same static `verifisci` build as the release archives.

**Protocol:** the server implements MCP `2025-06-18` (tool results carry `structuredContent`, tools declare
`outputSchema`). A client that requests an older version gets `2024-11-05` with text content only (no
`structuredContent`/`outputSchema`). Messages must be JSON objects with `jsonrpc: "2.0"` (else `-32600`); invalid
JSON is `-32700`; a panic in a handler becomes `-32603` and the server keeps serving. Tool calls run concurrently
(max 8, 60 s deadline each), so `ping` is never stuck behind a slow search; `notifications/cancelled` is honoured.
Invalid tool arguments return a result with `isError: true`.

| Tool | Arguments | Notes |
|---|---|---|
| `search_papers` | `query`; `limit` (1–50, 10), `source`, `year_from`, `year_to`, `sort`, `format` (`json`/`bibtex`) | per-source failures in `errors`; `isError` only if every source failed |
| `get_paper` | `identifier`; `type` | error text says "not found" (definitive) or "lookup failed" (proves nothing) |
| `read_paper` | `identifier`; `type`, `max_chars` (≥ -1, 20000), `include_full_text`, `abstract_only`, `conclusions_only` | same rules/JSON as CLI `read` |
| `cite_paper` | `identifier` and/or `identifiers` (≤ 25); `type`, `format` (`bibtex`/`apa`/`mla`) | combined output, unique BibTeX keys; failures in `errors`; `isError` only if none could be cited |
| `verify_citations` | `references` (≤ 25) **or** `bib` (BibTeX text, ≤ 200 entries); `check_metadata` | returns the verify report above; existence-only for `references` unless `check_metadata` (then `id\|title\|year\|first author`); `bib` always checks metadata |
| `lint_bib` | `bib` | offline lint, same as `verify --bib --lint` |

`verify_citations` returns the report (not `isError`) even when some references are `not_found` / `unknown`:
read each `status`. `isError` is reserved for invalid arguments.

## Semantic Scholar key

Optional. Set `SEMANTIC_SCHOLAR_API_KEY` (preferred) or `--semantic-key`. It is read at run time and never shown in
`--help`. Without it the `semantic` source reports an error, `CORPUSID` and non-doi.org/arxiv.org URL lookups fail
with an explicit message, and everything else works keyless. Free keys:
[semanticscholar.org](https://www.semanticscholar.org/product/api#api-key-form) (new keys can take up to a day to activate).

## Cache

Successful lookups are cached as JSON in the user cache dir (`$XDG_CACHE_HOME/verifisci`, usually
`~/.cache/verifisci`; macOS `~/Library/Caches/verifisci`): 1 hour (Semantic Scholar search: 30 minutes).
Failures are never cached. Files are written atomically with mode 0600 (directory 0700); expired entries are
deleted on read. PDFs are not cached. Clear with `rm -rf ~/.cache/verifisci`.

## For LLM agents

See [SKILL.md](SKILL.md) (install with `npx skills add hossam1522/VerifiSci`). Workflow: `search` → `read --summary`
→ `cite` / `search --format bibtex` → `verify` (`--check-metadata` or `--bib`, plus `--lint`) before delivering.
Only cite `found` references; treat `unknown` as "retry", not as "fake".

## License

See [LICENSE](LICENSE).
