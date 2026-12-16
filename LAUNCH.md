# VerifiSci launch pack (delete or keep — not part of the product)

## One-liner (repo description / directory entries)
Standalone Go CLI and MCP server for LLM agents to search, read, cite, and verify academic papers against OpenAlex, Crossref, arXiv, and Semantic Scholar.

Short (MCP Registry, ≤100 chars):
Search, read, cite and verify academic papers. Catches hallucinated citations.

## Show HN draft
Title: VerifiSci – catch LLM-hallucinated citations in your .bib (Go CLI + MCP server)

Body:
LLMs invent papers with plausible DOIs all the time. VerifiSci checks every reference
before it ships:

- One static Go binary (no Python/Node runtime): search OpenAlex/Crossref/arXiv/
  Semantic Scholar, read abstract+conclusions (not the whole PDF), cite, then verify.
- `verify --bib refs.bib` goes beyond existence: it compares title/first-author/year
  against the record and reports MISMATCH when a real DOI is attached to a fake title.
  Exit codes 0/1/2 (ok / definitely wrong / lookup failed) make it CI/pre-commit friendly.
  `--lint` is fully offline (duplicate keys/DOIs, missing fields).
- MCP server (`verifisci mcp`) exposes the same tools, plus an agent Skill
  (`npx skills add hossam1522/VerifiSci`) and an MCPB bundle on each release.

No API key needed to start (Semantic Scholar key optional via env). Demo GIF in the README.
MIT, single binary: curl -fsSL https://raw.githubusercontent.com/hossam1522/VerifiSci/main/install.sh | sh

First comment (pin): Happy to answer questions. Known limits are honest: verify checks
existence (+metadata when asked), never whether a paper supports a claim — read it for that.

## Reddit drafts
r/LocalLLaMA — title: "I built a tiny Go MCP server that catches hallucinated citations (verify + offline BibTeX lint)"
Body: short version of the HN text + GIF link + install one-liner.

r/LaTeX / r/GradSchool — title: "Check your .bib for invented papers before you submit"
Body: `verifisci verify --bib refs.bib --lint` (offline) and `--bib refs.bib --text`
(metadata check). GitHub Action snippet in README commands.

## Awesome-list entry (Sagargupta16/awesome-mcp-servers, category Search & Knowledge)
| [VerifiSci](https://github.com/hossam1522/VerifiSci) | Search, read, cite and verify academic papers; catches hallucinated citations | Go |

## MCP Registry (manual step, needs your GitHub OAuth)
1. Install publisher: download `mcp-publisher` from modelcontextprotocol/registry releases.
2. `mcp-publisher login github` (browser OAuth as hossam1522).
3. In repo root (server.json already readi): `mcp-publisher publish`
   - Note: identifier points at releases/download/v1.0.2/verifisci.mcpb — that asset must
     exist first (attached in the launch commit's release; see below).
4. Alternative without OAuth: attach verifisci.mcpb to the v1.0.2 release, then publish.

## skills.sh
No submission needed: first `npx skills add hossam1522/VerifiSci` indexes it.
Try it once yourself so the listing exists, then share the skills.sh page link.

## Release asset to attach
verifisci.mcpb (built from the v1.0.2 linux-amd64 binary; sha256 in server.json).
Attach to the v1.0.2 GitHub release so the registry identifier URL resolves.
