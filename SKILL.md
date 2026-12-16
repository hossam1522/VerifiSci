---
name: verifisci
description: Search, read, cite, and verify academic papers without hallucinating references. Use when asked to find references or literature, read a paper or arXiv/DOI link, generate BibTeX/APA/MLA citations, or verify citations in text or a .bib file.
---

# VerifiSci Academic Research Skill

Use `verifisci` to ground every academic claim and bibliography entry in real, verified metadata and paper text rather than model memory.

## Prerequisites

- `verifisci` binary available on `PATH` (install via `go install github.com/hossam1522/VerifiSci@latest` or pre-compiled release binary).
- Optional: `SEMANTIC_SCHOLAR_API_KEY` environment variable (or `--semantic-key`) to include Semantic Scholar in searches and lookups.
- Supported sources: `openalex` (default), `crossref`, `arxiv`, `semantic` (when key is set), and `all`.

## Standard Workflow

1. **Search for candidate papers**
   - MCP: `search_papers` with `query`, `limit`, and optional `source` / `year_from` / `year_to` / `sort`.
   - CLI: `verifisci search "<query>" --limit 10`
2. **Read before citing (save context tokens)**
   - Start with metadata, abstract, and conclusions only (`include_full_text: false` in MCP, or `--no-full-text` / `--summary` in CLI).
   - Pull full PDF text only when specific methods, numbers, or tables are needed.
3. **Generate exact citations**
   - MCP: `cite_paper` with `identifier`, `type`, and `format` (`bibtex`, `apa`, or `mla`).
   - CLI: `verifisci cite <identifier> --type <DOI|ARXIV|URL> --format <bibtex|apa|mla>`
4. **Verify every reference before finishing**
   - MCP: `verify_citations` with `references` (up to 25 DOIs, arXiv IDs, or URLs).
   - CLI: `verifisci verify <ref1> <ref2> ...` or `verifisci verify --bib references.bib`
   - Note: Verification confirms that a reference **exists** in academic databases; read the abstract/text to confirm it supports your claim.

## MCP Tools & CLI Equivalents

| Goal | MCP Tool | CLI Command |
|------|----------|-------------|
| Search papers | `search_papers` | `verifisci search "<query>" [--source openalex\|crossref\|arxiv\|semantic\|all] [--limit 10]` |
| Get paper metadata | `get_paper` | `verifisci get <identifier> [--type DOI\|ARXIV\|URL\|PMID\|CORPUSID]` |
| Read abstract/conclusions/PDF | `read_paper` | `verifisci read <identifier> [--no-full-text \| --abstract-only \| --conclusions-only]` |
| Format citation | `cite_paper` | `verifisci cite <identifier> [--format bibtex\|apa\|mla]` |
| Verify references exist | `verify_citations` | `verifisci verify <ref...> \| --bib <file.bib> \| --doi-file <file.txt>` |

## Guardrails

- **Never invent identifiers or metadata:** Never fabricate DOIs, arXiv IDs, author lists, years, venues, or BibTeX keys from memory.
- **Only cite `FOUND` results:** Every reference included in a response, paper, or `.bib` file must pass `verify_citations` / `verifisci verify`. Remove or flag any `NOT FOUND` entry.
- **Prefer summary reads first:** Use `include_full_text: false` (MCP) or `--no-full-text` (CLI) before requesting full PDF text to avoid flooding the context window.
- **Respect `verify` exit codes:** `verifisci verify` exits `0` only when all references are found and `1` if any reference is missing or invalid. Treat exit code `1` as a blocking failure to fix before delivering citations.
- **Distinguish existence from claim support:** `verify` checks whether a paper exists in OpenAlex/Crossref/arXiv/Semantic Scholar; it does not check whether the paper supports the user's statement—use `read_paper` / `verifisci read` for that.
