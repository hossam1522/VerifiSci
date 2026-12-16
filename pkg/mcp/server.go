package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/hossam1522/VerifiSci/pkg/format"
	"github.com/hossam1522/VerifiSci/pkg/models"
	"github.com/hossam1522/VerifiSci/pkg/sources"
	"github.com/hossam1522/VerifiSci/pkg/verify"
)

const (
	// ProtocolVersion is the newest MCP protocol version implemented (structuredContent +
	// outputSchema). It is answered to clients requesting it or anything later.
	ProtocolVersion = "2025-06-18"
	// LegacyProtocolVersion is answered to clients requesting an older version; in that
	// mode tool results carry text content only (no structuredContent / outputSchema).
	LegacyProtocolVersion = "2024-11-05"

	errCodeParseError     = -32700
	errCodeInvalidRequest = -32600
	errCodeMethodNotFound = -32601
	errCodeInvalidParams  = -32602
	errCodeInternal       = -32603

	// DefaultRequestTimeout bounds each tools/call.
	DefaultRequestTimeout = 60 * time.Second
	// maxConcurrentCalls bounds concurrently running tools/call handlers.
	maxConcurrentCalls = 8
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
// tools/call requests run concurrently (bounded, each with a deadline); every other
// method is answered inline, so ping is never queued behind a slow tool call.
type Server struct {
	backend Backend
	version string
	in      io.Reader
	out     io.Writer
	errOut  io.Writer

	timeout time.Duration
	sem     chan struct{}
	wmu     sync.Mutex     // serialises writes to out and errOut
	wg      sync.WaitGroup // in-flight tools/call responders
	mu      sync.Mutex     // guards inflight
	// inflight maps a request id (raw JSON) to its cancel func; whoever deletes the
	// entry first decides: the responder writes, a notifications/cancelled suppresses.
	inflight map[string]context.CancelFunc
	modern   atomic.Bool // negotiated ProtocolVersion (vs LegacyProtocolVersion)
}

// NewServer constructs an MCP stdio Server.
func NewServer(backend Backend, version string, in io.Reader, out io.Writer, errOut io.Writer) *Server {
	if version == "" {
		version = "dev"
	}
	if errOut == nil {
		errOut = io.Discard
	}
	return &Server{
		backend:  backend,
		version:  version,
		in:       in,
		out:      out,
		errOut:   errOut,
		timeout:  DefaultRequestTimeout,
		sem:      make(chan struct{}, maxConcurrentCalls),
		inflight: map[string]context.CancelFunc{},
	}
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
	Result  json.RawMessage `json:"result"`
	Error   json.RawMessage `json:"error"`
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

var nullID = json.RawMessage("null")

// Serve reads newline-delimited JSON-RPC messages until EOF, then waits for in-flight
// requests to be answered before returning.
func (s *Server) Serve() error {
	defer s.wg.Wait()
	reader := bufio.NewReader(s.in)
	for {
		line, err := reader.ReadBytes('\n')
		if trimmed := bytes.TrimSpace(line); len(trimmed) > 0 {
			s.processLine(trimmed)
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
	if !json.Valid(line) {
		s.writeError(nullID, errCodeParseError, "parse error: invalid JSON")
		return
	}
	if line[0] != '{' {
		s.writeError(nullID, errCodeInvalidRequest, "invalid request: message must be a JSON object (batches are not supported)")
		return
	}
	var req rpcRequest
	if err := json.Unmarshal(line, &req); err != nil {
		s.writeError(nullID, errCodeInvalidRequest, fmt.Sprintf("invalid request: %v", err))
		return
	}
	id := req.ID
	if id == nil {
		id = nullID
	}
	switch {
	case req.Method == "" && (req.Result != nil || req.Error != nil):
		return // a response to a server->client request we never make: ignore
	case req.JSONRPC != "2.0":
		s.writeError(id, errCodeInvalidRequest, `invalid request: jsonrpc must be "2.0"`)
	case req.Method == "":
		s.writeError(id, errCodeInvalidRequest, "invalid request: missing method")
	case req.ID == nil: // notification: never answered
		if req.Method == "notifications/cancelled" {
			s.cancel(req.Params)
		}
	case req.Method == "tools/call":
		s.startCall(req)
	default:
		s.writeJSON(s.handle(req))
	}
}

// startCall runs a tools/call in its own goroutine under the concurrency bound and the
// per-request deadline.
func (s *Server) startCall(req rpcRequest) {
	key := string(req.ID)
	ctx, cancel := context.WithTimeout(context.Background(), s.timeout)
	s.mu.Lock()
	s.inflight[key] = cancel
	s.mu.Unlock()

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer cancel()
		done := make(chan rpcResponse, 1)
		go func() {
			select {
			case s.sem <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-s.sem }() // held until the backend call really returns
			done <- s.handle(req)
		}()

		var resp rpcResponse
		select {
		case resp = <-done:
		case <-ctx.Done():
			resp = rpcResponse{JSONRPC: "2.0", ID: req.ID,
				Result: toolError(fmt.Sprintf("request timed out after %s", s.timeout))}
		}

		s.mu.Lock()
		_, live := s.inflight[key]
		delete(s.inflight, key)
		s.mu.Unlock()
		if live { // not cancelled by the client
			s.writeJSON(resp)
		}
	}()
}

func (s *Server) cancel(params json.RawMessage) {
	var p struct {
		RequestID json.RawMessage `json:"requestId"`
	}
	if json.Unmarshal(params, &p) != nil || p.RequestID == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if c, ok := s.inflight[string(p.RequestID)]; ok {
		delete(s.inflight, string(p.RequestID))
		c()
	}
}

// handle dispatches one request, converting a panic into a -32603 error so the server
// keeps serving.
func (s *Server) handle(req rpcRequest) (resp rpcResponse) {
	resp = rpcResponse{JSONRPC: "2.0", ID: req.ID}
	defer func() {
		if r := recover(); r != nil {
			s.logf("mcp: panic handling %s: %v", req.Method, r)
			resp.Result = nil
			resp.Error = &rpcError{Code: errCodeInternal, Message: fmt.Sprintf("internal error: %v", r)}
		}
	}()
	result, rpcErr := s.dispatch(req.Method, req.Params)
	if rpcErr != nil {
		resp.Error = rpcErr
	} else {
		resp.Result = result
	}
	return resp
}

func isDateVersion(v string) bool {
	if len(v) != 10 || v[4] != '-' || v[7] != '-' {
		return false
	}
	for i, c := range v {
		if i == 4 || i == 7 {
			continue
		}
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

func (s *Server) dispatch(method string, params json.RawMessage) (any, *rpcError) {
	switch method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(params, &p)
		version := LegacyProtocolVersion
		if isDateVersion(p.ProtocolVersion) && p.ProtocolVersion >= ProtocolVersion { // YYYY-MM-DD compares lexically
			version = ProtocolVersion
		}
		s.modern.Store(version == ProtocolVersion)
		return map[string]any{
			"protocolVersion": version,
			"serverInfo": map[string]string{
				"name":    "verifisci",
				"version": s.version,
			},
			"capabilities": map[string]any{
				"tools": map[string]any{},
			},
		}, nil

	case "notifications/initialized", "ping":
		return map[string]any{}, nil

	case "tools/list":
		return map[string]any{
			"tools": toolDefinitions(s.modern.Load()),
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
	if len(argsBytes) == 0 || string(argsBytes) == "null" {
		argsBytes = []byte("{}")
	}

	var res callToolResult
	switch call.Name {
	case "search_papers":
		res = s.callSearchPapers(argsBytes)
	case "get_paper":
		res = s.callGetPaper(argsBytes)
	case "read_paper":
		res = s.callReadPaper(argsBytes)
	case "cite_paper":
		res = s.callCitePaper(argsBytes)
	case "verify_citations":
		res = s.callVerifyCitations(argsBytes)
	case "lint_bib":
		res = callLintBib(argsBytes)
	default:
		return nil, &rpcError{Code: errCodeInvalidParams, Message: fmt.Sprintf("unknown tool: %s", call.Name)}
	}
	if !s.modern.Load() {
		res.StructuredContent = nil // not part of the legacy protocol
	}
	return res, nil
}

// LookupError words a failed GetPaper: a definitive not-found (models.ErrNotFound or a
// nil paper) versus a lookup that failed and proves nothing.
func LookupError(idType, identifier string, err error) string {
	if err == nil {
		return fmt.Sprintf("not found: %s %s", idType, identifier)
	}
	if errors.Is(err, models.ErrNotFound) {
		return "not found: " + err.Error()
	}
	return "lookup failed (not a definitive not-found; retry later): " + err.Error()
}

func (s *Server) callSearchPapers(rawArgs []byte) callToolResult {
	var args struct {
		Query    string `json:"query"`
		Limit    *int   `json:"limit"`
		Source   string `json:"source"`
		YearFrom string `json:"year_from"`
		YearTo   string `json:"year_to"`
		Sort     string `json:"sort"`
		Format   string `json:"format"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return toolError(fmt.Sprintf("invalid arguments: %v", err))
	}
	if strings.TrimSpace(args.Query) == "" {
		return toolError("query is required")
	}
	limit := 10
	if args.Limit != nil {
		limit = *args.Limit
	}
	if args.Sort == "" {
		args.Sort = "relevance"
	}
	if err := sources.ValidateSearchParams(limit, args.YearFrom, args.YearTo, args.Sort); err != nil {
		return toolError(err.Error())
	}
	if args.Source == "" {
		args.Source = "openalex"
	}
	sourceList, err := sources.ResolveSources(args.Source, s.backend.HasSemanticKey())
	if err != nil {
		return toolError(err.Error())
	}
	outFormat := strings.ToLower(args.Format)
	if outFormat == "" {
		outFormat = "json"
	}
	if outFormat != "json" && outFormat != "bibtex" {
		return toolError(fmt.Sprintf("unsupported format %q (expected json or bibtex)", args.Format))
	}

	res, err := s.backend.Search(args.Query, limit, args.YearFrom, args.YearTo, args.Sort, sourceList)
	if err != nil {
		msg := "search failed: " + err.Error()
		if res != nil && len(res.Errors) > 0 {
			msg = "every requested source failed:" + SourceErrorLines(res.Errors)
		}
		return toolError(msg)
	}
	if res == nil {
		res = &models.SearchResult{Query: args.Query, SourcesUsed: sourceList}
	}
	if res.Results == nil {
		res.Results = []models.Paper{}
	}
	if outFormat == "json" {
		return jsonToolResult(res)
	}

	text := format.BibTeXAll(res.Results)
	if text == "" {
		text = "% no results"
	}
	out := callToolResult{
		Content: []textContent{{Type: "text", Text: text}},
		StructuredContent: struct {
			*models.SearchResult
			BibTeX string `json:"bibtex"`
		}{res, text},
	}
	if len(res.Errors) > 0 {
		out.Content = append(out.Content, textContent{Type: "text", Text: "WARNING some sources failed:" + SourceErrorLines(res.Errors)})
	}
	return out
}

// SourceErrorLines renders per-source search errors as "\n- source: error" lines.
func SourceErrorLines(errs []models.SourceError) string {
	var sb strings.Builder
	for _, e := range errs {
		fmt.Fprintf(&sb, "\n- %s: %s", e.Source, e.Error)
	}
	return sb.String()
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
	idType, err := sources.NormalizeIDType(args.Type)
	if err != nil {
		return toolError(err.Error())
	}

	paper, err := s.backend.GetPaper(args.Identifier, idType)
	if err != nil || paper == nil {
		return toolError(LookupError(idType, args.Identifier, err))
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
	idType, err := sources.NormalizeIDType(args.Type)
	if err != nil {
		return toolError(err.Error())
	}
	maxChars := 20000
	if args.MaxChars != nil {
		maxChars = *args.MaxChars
	}
	noFullText := args.IncludeFullText != nil && !*args.IncludeFullText

	res, err := ReadPaper(s.backend, args.Identifier, idType, maxChars, noFullText, args.AbstractOnly, args.ConclusionsOnly)
	if err != nil {
		return toolError(err.Error())
	}
	return jsonToolResult(res)
}

// ReadPaper applies the read option rules shared by the CLI read command and the MCP
// read_paper tool, so both return identical JSON: full text is skipped when noFullText,
// abstractOnly, conclusionsOnly or maxChars == 0; abstractOnly / conclusionsOnly clear
// the other sections; maxChars < -1 is rejected.
func ReadPaper(b Backend, identifier, idType string, maxChars int, noFullText, abstractOnly, conclusionsOnly bool) (*models.ReadResult, error) {
	if maxChars < -1 {
		return nil, fmt.Errorf("invalid max chars %d: must be -1 (unlimited), 0 (omit full text) or positive", maxChars)
	}
	include := !noFullText && !abstractOnly && !conclusionsOnly && maxChars != 0
	if !include {
		maxChars = 0
	}
	res, err := b.ReadPaper(identifier, idType, maxChars, include)
	if err != nil {
		return nil, err
	}
	if res == nil {
		return nil, errors.New("failed to read paper")
	}
	out := *res
	switch {
	case abstractOnly:
		out.Conclusions, out.FullText = "", ""
	case conclusionsOnly:
		out.Abstract, out.FullText = "", ""
	case !include:
		out.FullText = ""
	}
	return &out, nil
}

type citeFailure struct {
	Identifier string `json:"identifier"`
	Error      string `json:"error"`
}

func (s *Server) callCitePaper(rawArgs []byte) callToolResult {
	var args struct {
		Identifier  string   `json:"identifier"`
		Identifiers []string `json:"identifiers"`
		Type        string   `json:"type"`
		Format      string   `json:"format"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return toolError(fmt.Sprintf("invalid arguments: %v", err))
	}
	ids := args.Identifiers
	if args.Identifier != "" {
		ids = append([]string{args.Identifier}, ids...)
	}
	if len(ids) == 0 {
		return toolError("identifier (or identifiers) is required")
	}
	if len(ids) > verify.MaxRefs {
		return toolError(fmt.Sprintf("too many identifiers (%d): maximum is %d", len(ids), verify.MaxRefs))
	}
	for _, id := range ids {
		if strings.TrimSpace(id) == "" {
			return toolError("identifiers must not be empty")
		}
	}
	idType, err := sources.NormalizeIDType(args.Type)
	if err != nil {
		return toolError(err.Error())
	}
	style := strings.ToLower(strings.TrimSpace(args.Format))
	if style == "" {
		style = "bibtex"
	}
	if _, err := format.Citations(nil, style); err != nil {
		return toolError(err.Error())
	}

	var papers []models.Paper
	failures := []citeFailure{}
	for _, id := range ids {
		paper, err := s.backend.GetPaper(id, idType)
		if err != nil || paper == nil {
			failures = append(failures, citeFailure{id, LookupError(idType, id, err)})
			continue
		}
		papers = append(papers, *paper)
	}
	if len(papers) == 0 {
		msgs := make([]string, len(failures))
		for i, f := range failures {
			msgs[i] = f.Error
		}
		return toolError(strings.Join(msgs, "\n"))
	}
	citation, _ := format.Citations(papers, style)

	structured := map[string]any{
		"identifiers": ids,
		"type":        idType,
		"format":      style,
		"citation":    citation,
		"errors":      failures,
	}
	if len(ids) == 1 {
		structured["identifier"] = ids[0]
	}
	out := callToolResult{
		Content:           []textContent{{Type: "text", Text: citation}},
		StructuredContent: structured,
	}
	if len(failures) > 0 {
		var sb strings.Builder
		sb.WriteString("WARNING could not cite:")
		for _, f := range failures {
			fmt.Fprintf(&sb, "\n- %s: %s", f.Identifier, f.Error)
		}
		out.Content = append(out.Content, textContent{Type: "text", Text: sb.String()})
	}
	return out
}

func (s *Server) callVerifyCitations(rawArgs []byte) callToolResult {
	var args struct {
		References    []string `json:"references"`
		Bib           string   `json:"bib"`
		CheckMetadata bool     `json:"check_metadata"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return toolError(fmt.Sprintf("invalid arguments: %v", err))
	}
	hasBib := strings.TrimSpace(args.Bib) != ""
	switch {
	case hasBib && len(args.References) > 0:
		return toolError("references and bib are mutually exclusive")
	case !hasBib && len(args.References) == 0:
		return toolError("provide references (a non-empty array of strings) or bib (BibTeX text)")
	case len(args.References) > verify.MaxRefs:
		return toolError(fmt.Sprintf("too many references (%d): maximum is %d (use bib for up to %d entries)", len(args.References), verify.MaxRefs, verify.MaxBibEntries))
	}

	var report verify.Report
	if hasBib {
		entries, warnings := verify.ParseBibChecked(args.Bib)
		if len(entries) == 0 {
			return toolError("no BibTeX entries found in bib")
		}
		if len(entries) > verify.MaxBibEntries {
			return toolError(fmt.Sprintf("too many BibTeX entries (%d): maximum is %d", len(entries), verify.MaxBibEntries))
		}
		report = verify.VerifyBibEntries(entries, s.backend.GetPaper)
		report.Warnings = append(report.Warnings, warnings...)
	} else {
		report = verify.VerifyRefsWithOptions(args.References, s.backend.GetPaper, verify.Options{CheckMetadata: args.CheckMetadata})
	}
	return callToolResult{
		Content:           []textContent{{Type: "text", Text: verify.FormatSummary(report)}},
		StructuredContent: report,
	}
}

// LintReport is the offline lint result shared by the CLI and the lint_bib tool.
type LintReport struct {
	Entries  int                `json:"entries"`
	Issues   []verify.LintIssue `json:"issues"`
	Warnings []string           `json:"warnings"`
}

// LintBib parses and lints BibTeX text offline. It errors when no entry is found.
func LintBib(text string) (LintReport, error) {
	entries, warnings := verify.ParseBibChecked(text)
	if len(entries) == 0 {
		return LintReport{}, errors.New("no BibTeX entries found")
	}
	r := LintReport{Entries: len(entries), Issues: verify.Lint(entries), Warnings: warnings}
	if r.Issues == nil {
		r.Issues = []verify.LintIssue{}
	}
	if r.Warnings == nil {
		r.Warnings = []string{}
	}
	return r, nil
}

// FormatLint renders a LintReport as human-readable lines.
func FormatLint(r LintReport) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "Linted %d entries: %d issue(s)", r.Entries, len(r.Issues))
	for _, w := range r.Warnings {
		sb.WriteString("\nWARNING " + w)
	}
	for _, i := range r.Issues {
		fmt.Fprintf(&sb, "\n%s: %s: %s", i.Key, i.Kind, i.Message)
	}
	return sb.String()
}

func callLintBib(rawArgs []byte) callToolResult {
	var args struct {
		Bib string `json:"bib"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return toolError(fmt.Sprintf("invalid arguments: %v", err))
	}
	r, err := LintBib(args.Bib)
	if err != nil {
		return toolError(err.Error())
	}
	return callToolResult{
		Content:           []textContent{{Type: "text", Text: FormatLint(r)}},
		StructuredContent: r,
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

func (s *Server) writeError(id json.RawMessage, code int, msg string) {
	s.writeJSON(rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: code, Message: msg}})
}

func (s *Server) logf(format string, a ...any) {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	fmt.Fprintf(s.errOut, format+"\n", a...)
}

func (s *Server) writeJSON(v any) {
	b, err := json.Marshal(v)
	if err != nil {
		s.logf("mcp marshal error: %v", err)
		return
	}
	b = append(b, '\n')
	s.wmu.Lock()
	defer s.wmu.Unlock()
	if _, err := s.out.Write(b); err != nil {
		fmt.Fprintf(s.errOut, "mcp write error: %v\n", err)
	}
}
