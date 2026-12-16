package mcp

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hossam1522/VerifiSci/pkg/models"
)

func callLine(id int, tool, args string) string {
	return fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":%q,"arguments":%s}}`, id, tool, args)
}

func toolResult(t *testing.T, resp map[string]any) (map[string]any, string) {
	t.Helper()
	res, ok := resp["result"].(map[string]any)
	if !ok {
		t.Fatalf("no result in %v", resp)
	}
	var text []string
	for _, c := range res["content"].([]any) {
		text = append(text, c.(map[string]any)["text"].(string))
	}
	return res, strings.Join(text, "\n")
}

func TestProtocolNegotiation(t *testing.T) {
	for _, tc := range []struct{ requested, want string }{
		{"2025-06-18", "2025-06-18"}, {"2026-01-01", "2025-06-18"}, {"2024-11-05", "2024-11-05"}, {"", "2024-11-05"}, {"invalid", "2024-11-05"},
	} {
		input := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":%q}}`, tc.requested) + "\n" +
			`{"jsonrpc":"2.0","id":2,"method":"tools/list"}` + "\n" +
			callLine(3, "get_paper", `{"identifier":"10.1038/nature14539"}`) + "\n"
		resps := runLines(t, &fakeBackend{}, input)
		if got := resps[0]["result"].(map[string]any)["protocolVersion"]; got != tc.want {
			t.Errorf("requested %q: protocolVersion %v, want %s", tc.requested, got, tc.want)
		}
		modern := tc.want == ProtocolVersion
		for _, tool := range resps[1]["result"].(map[string]any)["tools"].([]any) {
			if _, has := tool.(map[string]any)["outputSchema"]; has != modern {
				t.Errorf("requested %q: outputSchema present=%v", tc.requested, has)
			}
		}
		if _, has := resps[2]["result"].(map[string]any)["structuredContent"]; has != modern {
			t.Errorf("requested %q: structuredContent present=%v", tc.requested, has)
		}
	}
}

func TestMessageValidation(t *testing.T) {
	input := strings.Join([]string{
		`{"jsonrpc":"1.0","id":1,"method":"ping"}`,
		`[{"jsonrpc":"2.0","id":2,"method":"ping"}]`,
		`42`,
		`"hello"`,
		`{"jsonrpc":"2.0","id":3,"result":{}}`, // a response: ignored
		`{"jsonrpc":"2.0","id":4,"error":{"code":1,"message":"x"}}`, // a response: ignored
		`{"jsonrpc":"2.0","method":"notifications/whatever"}`,       // notification: no output
		`{"jsonrpc":"2.0","method":"tools/call","params":{"name":"get_paper","arguments":{"identifier":"10.1038/nature14539"}}}`,
		`{"jsonrpc":"2.0","id":9,"method":"ping"}`,
	}, "\n") + "\n"
	resps := runLines(t, &fakeBackend{}, input)
	if len(resps) != 5 {
		t.Fatalf("expected 5 responses, got %d: %v", len(resps), resps)
	}
	for _, r := range resps[:4] {
		if code := r["error"].(map[string]any)["code"].(float64); code != -32600 {
			t.Errorf("code = %v, want -32600: %v", code, r)
		}
	}
	if resps[4]["id"].(float64) != 9 || resps[4]["result"] == nil {
		t.Errorf("ping not answered: %v", resps[4])
	}
}

func TestReadPaperMaxCharsValidationKeepsServing(t *testing.T) {
	resps := runLines(t, &fakeBackend{}, callLine(1, "read_paper", `{"identifier":"1706.03762","max_chars":-5}`)+"\n"+
		`{"jsonrpc":"2.0","id":2,"method":"ping"}`+"\n")
	res, text := toolResult(t, resps[0])
	if res["isError"] != true || !strings.Contains(text, "max chars") || strings.Contains(text, "--") {
		t.Errorf("max_chars -5: %v %q", res, text)
	}
	if resps[1]["result"] == nil {
		t.Errorf("ping after error not answered: %v", resps[1])
	}
}

func TestPanicRecovery(t *testing.T) {
	fb := &fakeBackend{getHook: func(string) { panic("boom") }}
	var errOut bytes.Buffer
	var out bytes.Buffer
	in := callLine(1, "get_paper", `{"identifier":"10.1038/nature14539"}`) + "\n" + `{"jsonrpc":"2.0","id":2,"method":"ping"}` + "\n"
	if err := NewServer(fb, "t", strings.NewReader(in), &out, &errOut).Serve(); err != nil {
		t.Fatal(err)
	}
	resps := parseResponses(t, out.String())
	if len(resps) != 2 || resps[0]["error"].(map[string]any)["code"].(float64) != -32603 || resps[1]["result"] == nil {
		t.Fatalf("unexpected responses: %v", resps)
	}
	if !strings.Contains(errOut.String(), "boom") {
		t.Errorf("panic not logged to stderr: %q", errOut.String())
	}
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func waitFor(t *testing.T, buf *syncBuffer, substr string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(buf.String(), substr) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %q; output: %s", substr, buf.String())
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// startServer runs a server over a pipe; finish closes stdin and waits for Serve.
func startServer(t *testing.T, b Backend, timeout time.Duration) (send func(string), out *syncBuffer, finish func()) {
	pr, pw := io.Pipe()
	out = &syncBuffer{}
	srv := NewServer(b, "t", pr, out, io.Discard)
	if timeout > 0 {
		srv.timeout = timeout
	}
	done := make(chan error)
	go func() { done <- srv.Serve() }()
	send = func(line string) {
		if _, err := io.WriteString(pw, line+"\n"); err != nil {
			t.Fatal(err)
		}
	}
	finish = func() {
		pw.Close()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	return send, out, finish
}

func TestPingNotBlockedBySlowCallAndCancel(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{}, 2)
	fb := &fakeBackend{getHook: func(string) { started <- struct{}{}; <-release }}
	send, out, finish := startServer(t, fb, 0)

	send(callLine(1, "get_paper", `{"identifier":"10.1038/nature14539"}`))
	send(callLine(2, "get_paper", `{"identifier":"10.1038/nature14539"}`))
	<-started
	<-started
	send(`{"jsonrpc":"2.0","id":3,"method":"ping"}`)
	waitFor(t, out, `"id":3`) // answered while both calls are blocked
	send(`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":2,"reason":"user"}}`)
	send(`{"jsonrpc":"2.0","id":4,"method":"ping"}`) // lines are read in order: cancel was processed
	waitFor(t, out, `"id":4`)
	close(release)
	finish() // Serve must wait for id 1 before returning

	resps := parseResponses(t, out.String())
	if len(resps) != 3 || resps[0]["id"].(float64) != 1 || resps[1]["id"].(float64) != 3 {
		t.Fatalf("want responses for ids 1, 3, 4 only (2 was cancelled), got %v", resps)
	}
	if !strings.Contains(out.String(), "Deep learning") {
		t.Errorf("slow call result missing: %s", out.String())
	}
}

func TestToolCallTimeout(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	fb := &fakeBackend{getHook: func(string) { <-release }}
	send, out, finish := startServer(t, fb, 20*time.Millisecond)
	send(callLine(1, "get_paper", `{"identifier":"10.1038/nature14539"}`))
	waitFor(t, out, `"id":1`)
	finish()
	res, text := toolResult(t, parseResponses(t, out.String())[0])
	if res["isError"] != true || !strings.Contains(text, "timed out") {
		t.Errorf("timeout result = %v", res)
	}
}

func TestSearchSourceFailures(t *testing.T) {
	partial := &models.SearchResult{
		Query: "q", Results: []models.Paper{{Title: "A", Authors: []string{"Ann Lee"}, Year: "2020"}, {Title: "B", Authors: []string{"Ann Lee"}, Year: "2020"}},
		SourcesUsed: []string{"openalex", "crossref"}, Errors: []models.SourceError{{Source: "crossref", Error: "HTTP 503"}},
	}
	allFailed := &models.SearchResult{Query: "q", Results: []models.Paper{}, SourcesUsed: []string{"openalex"},
		Errors: []models.SourceError{{Source: "openalex", Error: "HTTP 500"}}}

	resps := runModern(t, &fakeBackend{searchRes: allFailed, searchErr: errors.New("all sources failed: HTTP 500")},
		callLine(1, "search_papers", `{"query":"q"}`)+"\n")
	res, text := toolResult(t, resps[0])
	if res["isError"] != true || !strings.Contains(text, "openalex: HTTP 500") {
		t.Errorf("all failed: %v", res)
	}

	resps = runModern(t, &fakeBackend{searchRes: partial}, callLine(1, "search_papers", `{"query":"q","source":"all"}`)+"\n"+
		callLine(2, "search_papers", `{"query":"q","format":"bibtex"}`)+"\n")
	res, _ = toolResult(t, resps[0])
	sc := res["structuredContent"].(map[string]any)
	if res["isError"] == true || len(sc["errors"].([]any)) != 1 {
		t.Errorf("partial failure: %v", res)
	}
	res, text = toolResult(t, resps[1])
	if res["isError"] == true || !strings.Contains(text, "{Lee2020") || !strings.Contains(text, "{Lee2020a,") ||
		!strings.Contains(text, "crossref: HTTP 503") {
		t.Errorf("bibtex search: %q", text)
	}
}

func TestEmptySearchResultsNeverNull(t *testing.T) {
	resps := runModern(t, &fakeBackend{searchRes: &models.SearchResult{Query: "q"}}, callLine(1, "search_papers", `{"query":"q"}`)+"\n")
	_, text := toolResult(t, resps[0])
	if !strings.Contains(text, `"results":[]`) {
		t.Errorf("results not []: %s", text)
	}
}

func TestArgumentValidation(t *testing.T) {
	bad := []struct{ tool, args string }{
		{"search_papers", `{"query":"q","limit":0}`},
		{"search_papers", `{"query":"q","limit":51}`},
		{"search_papers", `{"query":"q","source":"pubmed"}`},
		{"search_papers", `{"query":"q","sort":"newest"}`},
		{"search_papers", `{"query":"q","year_from":"20"}`},
		{"search_papers", `{"query":"q","year_from":"2021","year_to":"2020"}`},
		{"search_papers", `{"query":"q","format":"xml"}`},
		{"get_paper", `{"identifier":"x","type":"isbn"}`},
		{"get_paper", `{"identifier":"  "}`},
		{"read_paper", `{"identifier":"x","max_chars":-2}`},
		{"cite_paper", `{"identifier":"10.1038/nature14539","format":"bogus"}`},
		{"cite_paper", `{}`},
		{"verify_citations", `{}`},
		{"verify_citations", `{"references":["10.1038/nature14539"],"bib":"@article{a, doi={10.1/x}}"}`},
		{"lint_bib", `{"bib":"no entries here"}`},
	}
	var lines []string
	for i, b := range bad {
		lines = append(lines, callLine(i+1, b.tool, b.args))
	}
	resps := runLines(t, &fakeBackend{}, strings.Join(lines, "\n")+"\n")
	for i, r := range resps {
		if res, text := toolResult(t, r); res["isError"] != true {
			t.Errorf("%s %s: expected isError, got %q", bad[i].tool, bad[i].args, text)
		}
	}
	// Case-insensitive id type is accepted.
	resps = runLines(t, &fakeBackend{}, callLine(1, "get_paper", `{"identifier":"1706.03762","type":"arxiv"}`)+"\n")
	if res, text := toolResult(t, resps[0]); res["isError"] == true {
		t.Errorf("lowercase type rejected: %s", text)
	}
}

func TestGetPaperNotFoundVsLookupFailed(t *testing.T) {
	resps := runLines(t, &fakeBackend{}, callLine(1, "get_paper", `{"identifier":"10.9999/missing"}`)+"\n"+
		callLine(2, "get_paper", `{"identifier":"fail"}`)+"\n")
	if _, text := toolResult(t, resps[0]); !strings.HasPrefix(text, "not found") {
		t.Errorf("not found message = %q", text)
	}
	if _, text := toolResult(t, resps[1]); !strings.HasPrefix(text, "lookup failed") {
		t.Errorf("lookup failed message = %q", text)
	}
}

func TestCiteMultiple(t *testing.T) {
	resps := runModern(t, &fakeBackend{}, callLine(1, "cite_paper", `{"identifiers":["10.1038/nature14539","1706.03762","10.9999/missing"]}`)+"\n"+
		callLine(2, "cite_paper", `{"identifiers":["10.9999/missing"]}`)+"\n")
	res, text := toolResult(t, resps[0])
	sc := res["structuredContent"].(map[string]any)
	if res["isError"] == true || strings.Count(sc["citation"].(string), "@") != 2 || len(sc["errors"].([]any)) != 1 ||
		!strings.Contains(text, "10.9999/missing") {
		t.Errorf("partial cite: %v", res)
	}
	if res, _ := toolResult(t, resps[1]); res["isError"] != true {
		t.Errorf("all-failed cite should be isError: %v", res)
	}
}

func TestVerifyCheckMetadataBibAndLint(t *testing.T) {
	bib := `@article{lecun, title={Deep learning}, author={LeCun, Yann}, year={2015}, doi={10.1038/nature14539}}
@article{wrong, title={Something Else Entirely}, author={Nobody, A}, year={2015}, doi={10.1038/nature14539}}`
	input := strings.Join([]string{
		callLine(1, "verify_citations", `{"references":["10.1038/nature14539|Wrong Title Here|2015|LeCun"],"check_metadata":true}`),
		callLine(2, "verify_citations", `{"references":["10.1038/nature14539|Wrong Title Here|2015|LeCun"]}`),
		callLine(3, "verify_citations", fmt.Sprintf(`{"bib":%q}`, bib)),
		callLine(4, "lint_bib", fmt.Sprintf(`{"bib":%q}`, bib)),
	}, "\n") + "\n"
	resps := runModern(t, &fakeBackend{}, input)
	sc := func(i int) map[string]any {
		r, _ := toolResult(t, resps[i])
		return r["structuredContent"].(map[string]any)
	}
	if sc(0)["mismatch"].(float64) != 1 {
		t.Errorf("check_metadata: %v", sc(0))
	}
	if sc(1)["found"].(float64) != 0 { // without check_metadata the whole string is the id
		t.Errorf("existence-only ref with metadata: %v", sc(1))
	}
	if s := sc(2); s["found"].(float64) != 1 || s["mismatch"].(float64) != 1 {
		t.Errorf("bib verify: %v", s)
	}
	if s := sc(3); s["entries"].(float64) != 2 || len(s["issues"].([]any)) == 0 {
		t.Errorf("lint: %v", s)
	}
}
