---
name: verifisci
description: Search, read, cite, and verify academic papers without hallucinating references. Use when asked to find references or literature, read a paper or arXiv/DOI link, generate BibTeX/APA/MLA citations, or check citations in text or a .bib file.
---

# VerifiSci Academic Research Skill

Use `verifisci` (CLI) or its MCP tools to ground every bibliography entry in real metadata and paper text,
never in model memory.

## Setup

- Install the skill: `npx skills add hossam1522/VerifiSci`
- Install the binary (any one):
  - `curl -fsSL https://raw.githubusercontent.com/hossam1522/VerifiSci/main/install.sh | sh` (Linux/macOS; verifies the SHA-256 checksum)
  - `go install github.com/hossam1522/VerifiSci/cmd/verifisci@latest`
  - Release archives: `https://github.com/hossam1522/VerifiSci/releases/latest/download/verifisci-<os>-<arch>.tar.gz` (Windows: `.zip`)
- Register the MCP server (optional; CLI works without it). Put the key in `env`, never in `args`:

```json
{
  "mcpServers": {
    "verifisci": {
      "command": "verifisci",
      "args": ["mcp"],
      "env": { "SEMANTIC_SCHOLAR_API_KEY": "optional_key" }
    }
  }
}
```

- Optional `SEMANTIC_SCHOLAR_API_KEY`: adds the `semantic` source and enables `CORPUSID` and arbitrary-URL lookups.
  Everything else (OpenAlex, Crossref, arXiv, DOI, arXiv ID, PMID) works without a key.
- Optional `pdftotext` (poppler-utils) gives much cleaner PDF text for `read`.

## Workflow

1. **Search** for candidates.
   MCP `search_papers {query, limit, source, year_from, year_to, sort}` · CLI `verifisci search "<query>" --limit 10`
2. **Read summary first** (metadata, abstract, conclusions) to check the paper says what you need.
   MCP `read_paper {identifier, include_full_text: false}` · CLI `verifisci read <id> --summary --text`.
   Pull full text (`max_chars`, `--max-chars`) only for specific methods, numbers or quotes.
3. **Cite from metadata**, never by hand.
   MCP `cite_paper {identifiers: [...], format}` · CLI `verifisci cite <id1> <id2> --format bibtex`
   or a whole result list at once: `verifisci search "<query>" --format bibtex` (MCP `format: "bibtex"`). BibTeX keys come out unique.
4. **Verify before delivering**, including metadata:
   - `.bib`: `verifisci verify --bib refs.bib --lint` (offline: duplicates, missing fields, bad DOIs), then
     `verifisci verify --bib refs.bib` (existence + title/first author/year). MCP: `lint_bib {bib}`, `verify_citations {bib}`.
   - Inline refs: `verifisci verify --check-metadata "DOI|Title|Year|FirstAuthorSurname" ...`
     (MCP `verify_citations {references, check_metadata: true}`). Plain `verify <id>` checks existence only.

## Reading results

| `status` | CLI exit | What it means | What you must do |
|---|---|---|---|
| `found` | 0 (all found) | exists; supplied metadata matches | may cite |
| `not_found` | 1 | definitively no such record | remove it or find the correct identifier via `search`; never keep it |
| `mismatch` | 1 | exists but title/author/year differ (`mismatches` lists expected vs got) | fix the entry from the real metadata (`cite`), or you cited the wrong paper |
| `invalid` | 1 | unusable input (broken BibTeX entry, entry without DOI/arXiv/URL, empty ref) | fix the syntax and re-verify |
| `unknown` | 2 (if nothing worse) | lookup **failed** (network, rate limit, missing key): proves nothing | retry later or use another identifier/source; do **not** delete the reference and do **not** call it fake; tell the user it is unverified |

The same split applies elsewhere: `get`/`cite` exit 1 = not found, 2 = lookup failed; `search` exit 2 (MCP `isError`)
= every source failed, so zero results mean nothing. Per-source failures appear in the `errors` field of search results.
MCP tool errors say "not found" (definitive) or "lookup failed" (retry).

## Guardrails

- **Never invent** DOIs, arXiv IDs, authors, years, venues or BibTeX entries. Generate them with `cite` / `search --format bibtex`.
- **Only cite `found` references.** Anything else is fixed, re-verified, or explicitly flagged to the user as unverified.
- **`unknown` is not `not_found`:** retry or fix the lookup; never drop a reference only because a lookup failed.
- **Existence is not support:** `verify` proves a paper exists (and matches the metadata you gave), not that it
  supports your claim. Confirm support by reading the abstract/conclusions/text with `read`.
- **Check metadata, not just IDs:** a real DOI attached to a wrong title/author/year is a fabricated citation.
  Use `--check-metadata` or `--bib`, never bare existence checks, before delivering a bibliography.
- **Save context:** read with `--summary` / `include_full_text: false` before requesting full text.
