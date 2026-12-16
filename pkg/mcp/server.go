package mcp

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/hossam1522/VerifiSci/pkg/format"
	"github.com/hossam1522/VerifiSci/pkg/models"
	"github.com/hossam1522/VerifiSci/pkg/sources"
	"github.com/hossam1522/VerifiSci/pkg/verify"
)

const (
	// ProtocolVersion is the MCP protocol version implemented by this server.
	ProtocolVersion = "2024-11-05"

	errCodeParseError     = -32700
	errCodeInvalidRequest = -32600
	errCodeMethodNotFound = -32601
	errCodeInvalidParams  = -32602
)

// Backend abstracts academic lookup operations so the MCP server can be tested offline.
type Backend interface {
	Search(query string, limit int, yearFrom, yearTo, sortOrder string, sourcesList []string) (*models.SearchResult, error)
	GetPaper(identifier, idType string) (*models.Paper, error)
	ReadPaper(identifier, idType string, maxChars int, includeFullText bool) (*models.ReadResult, error)
	HasSemanticKey() bool
}

// DefaultBackend implements Backend using pkg/sources.
type DefaultBackend struct {
	SemanticKey string
}

// NewDefaultBackend returns a Backend backed by live academic source APIs.
func NewDefaultBackend(semanticKey string) *DefaultBackend {
	return &DefaultBackend{SemanticKey: semanticKey}
}

func (b *DefaultBackend) Search(query string, limit int, yearFrom, yearTo, sortOrder string, sourcesList []string) (*models.SearchResult, error) {
	return sources.SearchAll(query, limit, yearFrom, yearTo, sortOrder, sourcesList, b.SemanticKey)
}

func (b *DefaultBackend) GetPaper(identifier, idType string) (*models.Paper, error) {
	return sources.GetPaperDetails(identifier, idType, b.SemanticKey)
}

func (b *DefaultBackend) ReadPaper(identifier, idType string, maxChars int, includeFullText bool) (*models.ReadResult, error) {
	return sources.ReadPaper(identifier, idType, maxChars, includeFullText, b.SemanticKey)
}

func (b *DefaultBackend) HasSemanticKey() bool {
	return b.SemanticKey != ""
}

// Server serves MCP JSON-RPC 2.0 requests over newline-delimited stdio streams.
type Server struct {
	backend Backend
	version string
	in      io.Reader
	out     io.Writer
	errOut  io.Writer
}

// NewServer constructs an MCP stdio Server.
func NewServer(backend Backend, version string, in io.Reader, out io.Writer, errOut io.Writer) *Server {
	if version == "" {
		version = "dev"
	}
	return &Server{
		backend: backend,
		version: version,
		in:      in,
		out:     out,
		errOut:  errOut,
	}
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type textContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type callToolResult struct {
	Content           []textContent `json:"content"`
	StructuredContent any           `json:"structuredContent,omitempty"`
	IsError           bool          `json:"isError,omitempty"`
}

type toolDefinition struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

// Serve reads newline-delimited JSON-RPC messages until EOF.
func (s *Server) Serve() error {
	reader := bufio.NewReader(s.in)
	for {
		line, err := reader.ReadBytes('\n')
		if len(line) > 0 {
			trimmed := bytes.TrimSpace(line)
			if len(trimmed) > 0 {
				s.processLine(trimmed)
			}
		}
		if err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
	}
}

func (s *Server) processLine(line []byte) {
	if line[0] == '[' {
		var rawItems []json.RawMessage
		if err := json.Unmarshal(line, &rawItems); err != nil {
			s.writeResponse(rpcResponse{
				JSONRPC: "2.0",
				ID:      json.RawMessage("null"),
				Error:   &rpcError{Code: errCodeParseError, Message: fmt.Sprintf("parse error: %v", err)},
			})
			return
		}
		if len(rawItems) == 0 {
			s.writeResponse(rpcResponse{
				JSONRPC: "2.0",
				ID:      json.RawMessage("null"),
				Error:   &rpcError{Code: errCodeInvalidRequest, Message: "invalid request: empty batch"},
			})
			return
		}

		var responses []rpcResponse
		for _, item := range rawItems {
			if resp := s.handleRawRequest(bytes.TrimSpace(item)); resp != nil {
				responses = append(responses, *resp)
			}
		}
		if len(responses) > 0 {
			s.writeJSON(responses)
		}
		return
	}

	if resp := s.handleRawRequest(line); resp != nil {
		s.writeResponse(*resp)
	}
}

func (s *Server) handleRawRequest(raw []byte) *rpcResponse {
	var req rpcRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return &rpcResponse{
			JSONRPC: "2.0",
			ID:      json.RawMessage("null"),
			Error:   &rpcError{Code: errCodeParseError, Message: fmt.Sprintf("parse error: %v", err)},
		}
	}

	isNotification := len(bytes.TrimSpace(req.ID)) == 0
	if req.Method == "" {
		if isNotification {
			return nil
		}
		return &rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &rpcError{Code: errCodeInvalidRequest, Message: "invalid request: missing method"},
		}
	}

	if isNotification {
		// Notifications (including notifications/initialized) must receive no reply.
		return nil
	}

	result, rpcErr := s.dispatch(req.Method, req.Params)
	if rpcErr != nil {
		return &rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   rpcErr,
		}
	}

	return &rpcResponse{
		JSONRPC: "2.0",
		ID:      req.ID,
		Result:  result,
	}
}

func (s *Server) dispatch(method string, params json.RawMessage) (any, *rpcError) {
	switch method {
	case "initialize":
		return map[string]any{
			"protocolVersion": ProtocolVersion,
			"serverInfo": map[string]string{
				"name":    "verifisci",
				"version": s.version,
			},
			"capabilities": map[string]any{
				"tools": map[string]any{},
			},
		}, nil

	case "notifications/initialized":
		return map[string]any{}, nil

	case "ping":
		return map[string]any{}, nil

	case "tools/list":
		return map[string]any{
			"tools": toolDefinitions(),
		}, nil

	case "tools/call":
		return s.handleToolCall(params)

	default:
		return nil, &rpcError{
			Code:    errCodeMethodNotFound,
			Message: fmt.Sprintf("method not found: %s", method),
		}
	}
}

func (s *Server) handleToolCall(params json.RawMessage) (any, *rpcError) {
	var call struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if len(bytes.TrimSpace(params)) == 0 {
		return nil, &rpcError{Code: errCodeInvalidParams, Message: "missing params"}
	}
	if err := json.Unmarshal(params, &call); err != nil {
		return nil, &rpcError{Code: errCodeInvalidParams, Message: fmt.Sprintf("invalid params: %v", err)}
	}
	if call.Name == "" {
		return nil, &rpcError{Code: errCodeInvalidParams, Message: "missing tool name"}
	}

	argsBytes := bytes.TrimSpace(call.Arguments)
	if len(argsBytes) == 0 {
		argsBytes = []byte("{}")
	}

	switch call.Name {
	case "search_papers":
		return s.callSearchPapers(argsBytes), nil
	case "get_paper":
		return s.callGetPaper(argsBytes), nil
	case "read_paper":
		return s.callReadPaper(argsBytes), nil
	case "cite_paper":
		return s.callCitePaper(argsBytes), nil
	case "verify_citations":
		return s.callVerifyCitations(argsBytes), nil
	default:
		return nil, &rpcError{Code: errCodeInvalidParams, Message: fmt.Sprintf("unknown tool: %s", call.Name)}
	}
}

func (s *Server) callSearchPapers(rawArgs []byte) callToolResult {
	var args struct {
		Query    string `json:"query"`
		Limit    int    `json:"limit"`
		Source   string `json:"source"`
		YearFrom string `json:"year_from"`
		YearTo   string `json:"year_to"`
		Sort     string `json:"sort"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return toolError(fmt.Sprintf("invalid arguments: %v", err))
	}
	if strings.TrimSpace(args.Query) == "" {
		return toolError("query is required")
	}
	if args.Limit <= 0 {
		args.Limit = 10
	}
	if args.Sort == "" {
		args.Sort = "relevance"
	}

	source := strings.ToLower(strings.TrimSpace(args.Source))
	if source == "" {
		source = "openalex"
	}
	var sourceList []string
	if source == "all" {
		sourceList = []string{"openalex", "crossref", "arxiv"}
		if s.backend.HasSemanticKey() {
			sourceList = append(sourceList, "semantic")
		}
	} else {
		sourceList = []string{source}
	}

	res, err := s.backend.Search(args.Query, args.Limit, args.YearFrom, args.YearTo, args.Sort, sourceList)
	if err != nil {
		return toolError(fmt.Sprintf("search error: %v", err))
	}
	return jsonToolResult(res)
}

func (s *Server) callGetPaper(rawArgs []byte) callToolResult {
	var args struct {
		Identifier string `json:"identifier"`
		Type       string `json:"type"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return toolError(fmt.Sprintf("invalid arguments: %v", err))
	}
	if strings.TrimSpace(args.Identifier) == "" {
		return toolError("identifier is required")
	}
	if args.Type == "" {
		args.Type = "DOI"
	}

	paper, err := s.backend.GetPaper(args.Identifier, args.Type)
	if err != nil || paper == nil {
		if err != nil {
			return toolError(err.Error())
		}
		return toolError(fmt.Sprintf("could not find paper with %s: %s", args.Type, args.Identifier))
	}
	return jsonToolResult(paper)
}

func (s *Server) callReadPaper(rawArgs []byte) callToolResult {
	var args struct {
		Identifier      string `json:"identifier"`
		Type            string `json:"type"`
		MaxChars        *int   `json:"max_chars"`
		IncludeFullText *bool  `json:"include_full_text"`
		AbstractOnly    bool   `json:"abstract_only"`
		ConclusionsOnly bool   `json:"conclusions_only"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return toolError(fmt.Sprintf("invalid arguments: %v", err))
	}
	if strings.TrimSpace(args.Identifier) == "" {
		return toolError("identifier is required")
	}
	if args.Type == "" {
		args.Type = "DOI"
	}

	maxChars := 20000
	if args.MaxChars != nil {
		maxChars = *args.MaxChars
	}
	includeFullText := true
	if args.IncludeFullText != nil {
		includeFullText = *args.IncludeFullText
	}

	effIncludeFullText := includeFullText && !args.AbstractOnly && !args.ConclusionsOnly && maxChars != 0
	effMaxChars := maxChars
	if !effIncludeFullText {
		effMaxChars = 0
	}

	res, err := s.backend.ReadPaper(args.Identifier, args.Type, effMaxChars, effIncludeFullText)
	if err != nil || res == nil {
		if err != nil {
			return toolError(err.Error())
		}
		return toolError("failed to read paper")
	}

	out := *res
	if args.AbstractOnly {
		out.Conclusions = ""
		out.FullText = ""
	} else if args.ConclusionsOnly {
		out.Abstract = ""
		out.FullText = ""
	} else if !effIncludeFullText {
		out.FullText = ""
	}

	return jsonToolResult(&out)
}

func (s *Server) callCitePaper(rawArgs []byte) callToolResult {
	var args struct {
		Identifier string `json:"identifier"`
		Type       string `json:"type"`
		Format     string `json:"format"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return toolError(fmt.Sprintf("invalid arguments: %v", err))
	}
	if strings.TrimSpace(args.Identifier) == "" {
		return toolError("identifier is required")
	}
	idType := args.Type
	if idType == "" {
		idType = "DOI"
	}
	fmtName := strings.ToLower(strings.TrimSpace(args.Format))
	if fmtName == "" {
		fmtName = "bibtex"
	}
	if fmtName != "bibtex" && fmtName != "apa" && fmtName != "mla" {
		return toolError(fmt.Sprintf("unsupported citation format %q (expected bibtex, apa, or mla)", args.Format))
	}

	paper, err := s.backend.GetPaper(args.Identifier, idType)
	if err != nil || paper == nil {
		if err != nil {
			return toolError(err.Error())
		}
		return toolError(fmt.Sprintf("could not find paper with %s: %s", idType, args.Identifier))
	}

	var citation string
	switch fmtName {
	case "apa":
		citation = format.APA(*paper)
	case "mla":
		citation = format.MLA(*paper)
	default:
		citation = format.BibTeX(*paper)
	}

	return callToolResult{
		Content: []textContent{{Type: "text", Text: citation}},
		StructuredContent: map[string]string{
			"identifier": args.Identifier,
			"type":       idType,
			"format":     fmtName,
			"citation":   citation,
		},
	}
}

func (s *Server) callVerifyCitations(rawArgs []byte) callToolResult {
	var args struct {
		References []string `json:"references"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return toolError(fmt.Sprintf("invalid arguments: %v", err))
	}
	if len(args.References) == 0 {
		return toolError("references must be a non-empty array of strings")
	}
	if len(args.References) > verify.MaxRefs {
		return toolError(fmt.Sprintf("too many references (%d): maximum is %d", len(args.References), verify.MaxRefs))
	}

	report := verify.VerifyRefs(args.References, s.backend.GetPaper)
	return callToolResult{
		Content:           []textContent{{Type: "text", Text: verify.FormatSummary(report)}},
		StructuredContent: report,
	}
}

func jsonToolResult(v any) callToolResult {
	b, err := json.Marshal(v)
	if err != nil {
		return toolError(fmt.Sprintf("error marshalling result: %v", err))
	}
	return callToolResult{
		Content:           []textContent{{Type: "text", Text: string(b)}},
		StructuredContent: v,
	}
}

func toolError(msg string) callToolResult {
	return callToolResult{
		Content: []textContent{{Type: "text", Text: msg}},
		IsError: true,
	}
}

func (s *Server) writeResponse(resp rpcResponse) {
	s.writeJSON(resp)
}

func (s *Server) writeJSON(v any) {
	b, err := json.Marshal(v)
	if err != nil {
		if s.errOut != nil {
			fmt.Fprintf(s.errOut, "mcp marshal error: %v\n", err)
		}
		return
	}
	b = append(b, '\n')
	if _, err := s.out.Write(b); err != nil && s.errOut != nil {
		fmt.Fprintf(s.errOut, "mcp write error: %v\n", err)
	}
}

func toolDefinitions() []toolDefinition {
	return []toolDefinition{
		{
			Name:        "search_papers",
			Description: "Search academic literature across OpenAlex, Crossref, arXiv, and (when configured) Semantic Scholar.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query": map[string]any{
						"type":        "string",
						"description": "Search query string",
					},
					"limit": map[string]any{
						"type":        "integer",
						"description": "Maximum number of results to return",
						"default":     10,
					},
					"source": map[string]any{
						"type":        "string",
						"description": "Data source to search",
						"enum":        []string{"openalex", "crossref", "arxiv", "semantic", "all"},
						"default":     "openalex",
					},
					"year_from": map[string]any{
						"type":        "string",
						"description": "Filter results published from this year (YYYY)",
					},
					"year_to": map[string]any{
						"type":        "string",
						"description": "Filter results published up to this year (YYYY)",
					},
					"sort": map[string]any{
						"type":        "string",
						"description": "Result sort order",
						"enum":        []string{"relevance", "citations", "date"},
						"default":     "relevance",
					},
				},
				"required": []string{"query"},
			},
		},
		{
			Name:        "get_paper",
			Description: "Fetch full bibliographic metadata for a paper by DOI, arXiv ID, URL, PMID, or Semantic Scholar Corpus ID.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"identifier": map[string]any{
						"type":        "string",
						"description": "Paper identifier (DOI, arXiv ID, URL, PMID, or Corpus ID)",
					},
					"type": map[string]any{
						"type":        "string",
						"description": "Identifier type",
						"enum":        []string{"DOI", "ARXIV", "URL", "PMID", "CORPUSID"},
						"default":     "DOI",
					},
				},
				"required": []string{"identifier"},
			},
		},
		{
			Name:        "read_paper",
			Description: "Read paper metadata, abstract, conclusions, and optionally full PDF text (when open-access PDF is available, such as arXiv).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"identifier": map[string]any{
						"type":        "string",
						"description": "Paper identifier (DOI, arXiv ID, URL, PMID, or Corpus ID)",
					},
					"type": map[string]any{
						"type":        "string",
						"description": "Identifier type",
						"enum":        []string{"DOI", "ARXIV", "URL", "PMID", "CORPUSID"},
						"default":     "DOI",
					},
					"max_chars": map[string]any{
						"type":        "integer",
						"description": "Maximum characters of full text (-1 for unlimited, 0 to omit)",
						"default":     20000,
					},
					"include_full_text": map[string]any{
						"type":        "boolean",
						"description": "Whether to include extracted PDF full text",
						"default":     true,
					},
					"abstract_only": map[string]any{
						"type":        "boolean",
						"description": "Return only metadata and abstract",
						"default":     false,
					},
					"conclusions_only": map[string]any{
						"type":        "boolean",
						"description": "Return only metadata and conclusions",
						"default":     false,
					},
				},
				"required": []string{"identifier"},
			},
		},
		{
			Name:        "cite_paper",
			Description: "Generate a formatted citation (BibTeX, APA, or MLA) from verified paper metadata.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"identifier": map[string]any{
						"type":        "string",
						"description": "Paper identifier",
					},
					"type": map[string]any{
						"type":        "string",
						"description": "Identifier type",
						"enum":        []string{"DOI", "ARXIV", "URL", "PMID", "CORPUSID"},
						"default":     "DOI",
					},
					"format": map[string]any{
						"type":        "string",
						"description": "Citation format",
						"enum":        []string{"bibtex", "apa", "mla"},
						"default":     "bibtex",
					},
				},
				"required": []string{"identifier"},
			},
		},
		{
			Name:        "verify_citations",
			Description: "Verify whether up to 25 paper references (DOIs, arXiv IDs, or URLs) exist in academic databases. Checks existence only, not claim support.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"references": map[string]any{
						"type":        "array",
						"description": "List of DOIs, arXiv IDs, or doi.org/arxiv.org URLs to verify (max 25)",
						"items": map[string]any{
							"type": "string",
						},
						"minItems": 1,
						"maxItems": verify.MaxRefs,
					},
				},
				"required": []string{"references"},
			},
		},
	}
}
