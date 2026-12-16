package mcp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/hossam1522/VerifiSci/pkg/models"
)

type fakeBackend struct {
	mu             sync.Mutex // tools/call runs concurrently
	hasSemanticKey bool
	lastSources    []string
	searchErr      error
	searchRes      *models.SearchResult    // returned instead of the default result when set
	getHook        func(identifier string) // runs first in GetPaper (may block or panic)
}

func (f *fakeBackend) HasSemanticKey() bool {
	return f.hasSemanticKey
}

func (f *fakeBackend) Search(query string, limit int, yearFrom, yearTo, sortOrder string, sourcesList []string) (*models.SearchResult, error) {
	f.mu.Lock()
	f.lastSources = append([]string(nil), sourcesList...)
	f.mu.Unlock()
	if f.searchRes != nil || f.searchErr != nil {
		return f.searchRes, f.searchErr
	}
	return &models.SearchResult{
		Query:        query,
		TotalResults: 1,
		SourcesUsed:  sourcesList,
		Results: []models.Paper{
			{
				Title:   "Attention Is All You Need",
				Authors: []string{"Ashish Vaswani"},
				Year:    "2017",
				ArXivID: "1706.03762",
				Source:  "arxiv",
			},
		},
	}, nil
}

func (f *fakeBackend) GetPaper(identifier, idType string) (*models.Paper, error) {
	if f.getHook != nil {
		f.getHook(identifier)
	}
	if identifier == "fail" {
		return nil, fmt.Errorf("openalex: HTTP 503")
	}
	if identifier == "10.1038/nature14539" {
		return &models.Paper{
			Title:   "Deep learning",
			Authors: []string{"Yann LeCun", "Yoshua Bengio", "Geoffrey Hinton"},
			Year:    "2015",
			DOI:     "10.1038/nature14539",
			Journal: "Nature",
			Volume:  "521",
			Pages:   "436-444",
			Source:  "openalex",
		}, nil
	}
	if identifier == "1706.03762" {
		return &models.Paper{
			Title:   "Attention Is All You Need",
			Authors: []string{"Ashish Vaswani"},
			Year:    "2017",
			ArXivID: "1706.03762",
			URL:     "https://arxiv.org/abs/1706.03762",
			Source:  "arxiv",
		}, nil
	}
	return nil, fmt.Errorf("paper %s: %w", identifier, models.ErrNotFound)
}

func (f *fakeBackend) ReadPaper(identifier, idType string, maxChars int, includeFullText bool) (*models.ReadResult, error) {
	if identifier == "bad" {
		return nil, fmt.Errorf("read failure")
	}
	res := &models.ReadResult{
		Identifier:   identifier,
		IDType:       idType,
		Metadata:     &models.Paper{Title: "Attention Is All You Need", Year: "2017"},
		Abstract:     "The dominant sequence transduction models...",
		Conclusions:  "We presented the Transformer...",
		SourceOfText: "pdf",
	}
	if includeFullText && maxChars != 0 {
		res.FullText = "Full text body..."
	}
	return res, nil
}

func runLines(t *testing.T, backend Backend, input string) []map[string]any {
	t.Helper()
	var out, errOut bytes.Buffer
	srv := NewServer(backend, "v1.0.0-test", strings.NewReader(input), &out, &errOut)
	if err := srv.Serve(); err != nil {
		t.Fatalf("Serve failed: %v", err)
	}
	return parseResponses(t, out.String())
}

// parseResponses decodes output lines ordered by numeric id (null ids first): tools/call
// responses are concurrent, so arrival order is not deterministic.
func parseResponses(t *testing.T, output string) []map[string]any {
	t.Helper()
	var responses []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(output), "\n") {
		if line == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("invalid response JSON line %q: %v", line, err)
		}
		responses = append(responses, m)
	}
	idOf := func(m map[string]any) float64 {
		if f, ok := m["id"].(float64); ok {
			return f
		}
		return -1
	}
	sort.SliceStable(responses, func(i, j int) bool { return idOf(responses[i]) < idOf(responses[j]) })
	return responses
}

const initModern = `{"jsonrpc":"2.0","id":0,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`

// runModern negotiates 2025-06-18 first (structuredContent enabled) and drops that reply.
func runModern(t *testing.T, backend Backend, input string) []map[string]any {
	t.Helper()
	return runLines(t, backend, initModern+"\n"+input)[1:]
}

func TestInitializePingAndToolsList(t *testing.T) {
	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"ping"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/list"}`,
	}, "\n") + "\n"

	resps := runLines(t, &fakeBackend{}, input)
	// Notification gets NO reply, so 3 responses expected.
	if len(resps) != 3 {
		t.Fatalf("expected 3 responses, got %d: %v", len(resps), resps)
	}

	// 1. initialize
	initRes := resps[0]["result"].(map[string]any)
	if initRes["protocolVersion"] != "2024-11-05" {
		t.Errorf("protocolVersion = %v", initRes["protocolVersion"])
	}
	serverInfo := initRes["serverInfo"].(map[string]any)
	if serverInfo["name"] != "verifisci" || serverInfo["version"] != "v1.0.0-test" {
		t.Errorf("unexpected serverInfo: %v", serverInfo)
	}
	caps := initRes["capabilities"].(map[string]any)
	if _, ok := caps["tools"]; !ok {
		t.Errorf("missing capabilities.tools")
	}

	// 2. ping
	pingRes := resps[1]["result"].(map[string]any)
	if len(pingRes) != 0 {
		t.Errorf("expected empty ping result, got %v", pingRes)
	}

	// 3. tools/list
	listRes := resps[2]["result"].(map[string]any)
	tools := listRes["tools"].([]any)
	if len(tools) != 6 {
		t.Fatalf("expected 6 tools, got %d", len(tools))
	}

	gotTools := map[string]map[string]any{}
	for _, raw := range tools {
		tool := raw.(map[string]any)
		gotTools[tool["name"].(string)] = tool
	}

	expectedNames := []string{"search_papers", "get_paper", "read_paper", "cite_paper", "verify_citations", "lint_bib"}
	for _, name := range expectedNames {
		if _, ok := gotTools[name]; !ok {
			t.Fatalf("missing tool %q", name)
		}
	}

	checkRequired := func(toolName string, want []any) {
		schema := gotTools[toolName]["inputSchema"].(map[string]any)
		got := schema["required"].([]any)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s required = %v, want %v", toolName, got, want)
		}
	}
	checkRequired("search_papers", []any{"query"})
	checkRequired("get_paper", []any{"identifier"})
	checkRequired("read_paper", []any{"identifier"})
	checkRequired("lint_bib", []any{"bib"})
	if _, ok := gotTools["search_papers"]["outputSchema"]; ok {
		t.Error("legacy protocol must not advertise outputSchema")
	}

	checkEnum := func(toolName, prop string, want []any) {
		schema := gotTools[toolName]["inputSchema"].(map[string]any)
		props := schema["properties"].(map[string]any)
		p := props[prop].(map[string]any)
		got := p["enum"].([]any)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s.%s enum = %v, want %v", toolName, prop, got, want)
		}
	}
	checkEnum("search_papers", "source", []any{"openalex", "crossref", "arxiv", "semantic", "all"})
	checkEnum("search_papers", "sort", []any{"relevance", "citations", "date"})
	checkEnum("get_paper", "type", []any{"DOI", "ARXIV", "URL", "PMID", "CORPUSID"})
	checkEnum("cite_paper", "format", []any{"bibtex", "apa", "mla"})
}

func TestErrorsAndRecovery(t *testing.T) {
	input := strings.Join([]string{
		`{not valid json`,
		`{"jsonrpc":"2.0","id":10,"method":"unknown/method"}`,
		`{"jsonrpc":"2.0","id":11,"method":"ping"}`,
	}, "\n") + "\n"

	resps := runLines(t, &fakeBackend{}, input)
	if len(resps) != 3 {
		t.Fatalf("expected 3 responses, got %d", len(resps))
	}

	err0 := resps[0]["error"].(map[string]any)
	if int(err0["code"].(float64)) != -32700 {
		t.Errorf("malformed JSON code = %v, want -32700", err0["code"])
	}

	err1 := resps[1]["error"].(map[string]any)
	if int(err1["code"].(float64)) != -32601 {
		t.Errorf("unknown method code = %v, want -32601", err1["code"])
	}

	if _, ok := resps[2]["result"]; !ok {
		t.Errorf("expected valid ping after error recovery, got %v", resps[2])
	}
}

func TestToolsCallAllFiveTools(t *testing.T) {
	// Test search_papers "all" expansion without and with semantic key
	fbNoKey := &fakeBackend{hasSemanticKey: false}
	resps := runModern(t, fbNoKey, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"search_papers","arguments":{"query":"attention","source":"all"}}}`+"\n")
	if !reflect.DeepEqual(fbNoKey.lastSources, []string{"openalex", "crossref", "arxiv"}) {
		t.Errorf("all without key = %v", fbNoKey.lastSources)
	}
	callRes := resps[0]["result"].(map[string]any)
	if callRes["isError"] == true {
		t.Fatalf("unexpected tool error: %v", callRes)
	}
	if _, ok := callRes["structuredContent"]; !ok {
		t.Errorf("missing structuredContent in search_papers")
	}

	fbWithKey := &fakeBackend{hasSemanticKey: true}
	_ = runLines(t, fbWithKey, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"search_papers","arguments":{"query":"attention","source":"all"}}}`+"\n")
	if !reflect.DeepEqual(fbWithKey.lastSources, []string{"openalex", "crossref", "arxiv", "semantic"}) {
		t.Errorf("all with key = %v", fbWithKey.lastSources)
	}

	// Test search_papers error -> isError=true
	fbErr := &fakeBackend{searchErr: fmt.Errorf("upstream down")}
	errResps := runLines(t, fbErr, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"search_papers","arguments":{"query":"attention"}}}`+"\n")
	if errResps[0]["result"].(map[string]any)["isError"] != true {
		t.Errorf("expected isError=true on search failure")
	}

	// Test get_paper, read_paper (abstract_only & conclusions_only), cite_paper, verify_citations
	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"get_paper","arguments":{"identifier":"10.1038/nature14539"}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"read_paper","arguments":{"identifier":"1706.03762","type":"ARXIV","abstract_only":true}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"read_paper","arguments":{"identifier":"1706.03762","type":"ARXIV","conclusions_only":true}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"cite_paper","arguments":{"identifier":"10.1038/nature14539","format":"apa"}}}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"verify_citations","arguments":{"references":["10.1038/nature14539","https://arxiv.org/abs/1706.03762","10.9999/bad"]}}}`,
	}, "\n") + "\n"

	resps = runModern(t, &fakeBackend{}, input)
	if len(resps) != 5 {
		t.Fatalf("expected 5 responses, got %d", len(resps))
	}

	// get_paper
	getSC := resps[0]["result"].(map[string]any)["structuredContent"].(map[string]any)
	if getSC["title"] != "Deep learning" {
		t.Errorf("unexpected get_paper title: %v", getSC["title"])
	}

	// read_paper abstract_only
	absSC := resps[1]["result"].(map[string]any)["structuredContent"].(map[string]any)
	if absSC["abstract"] == "" || absSC["conclusions"] != "" || absSC["full_text"] != "" {
		t.Errorf("abstract_only did not clear other fields: %v", absSC)
	}

	// read_paper conclusions_only
	concSC := resps[2]["result"].(map[string]any)["structuredContent"].(map[string]any)
	if concSC["conclusions"] == "" || concSC["abstract"] != "" || concSC["full_text"] != "" {
		t.Errorf("conclusions_only did not clear other fields: %v", concSC)
	}

	// cite_paper
	citeRes := resps[3]["result"].(map[string]any)
	citeSC := citeRes["structuredContent"].(map[string]any)
	if citeSC["format"] != "apa" || !strings.Contains(citeSC["citation"].(string), "Nature") {
		t.Errorf("unexpected cite_paper structuredContent: %v", citeSC)
	}

	// verify_citations
	verRes := resps[4]["result"].(map[string]any)
	if verRes["isError"] == true {
		t.Errorf("verify_citations should not set isError for individual missing ref")
	}
	verSC := verRes["structuredContent"].(map[string]any)
	if int(verSC["total"].(float64)) != 3 || int(verSC["found"].(float64)) != 2 || int(verSC["not_found"].(float64)) != 1 {
		t.Errorf("unexpected verify_citations counts: %v", verSC)
	}
}
