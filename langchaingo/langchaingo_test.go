package langchaingo_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	wikivectors "github.com/wikivectors/wikivectors-go"
	"github.com/wikivectors/wikivectors-go/langchaingo"
)

// lcTool mirrors github.com/tmc/langchaingo/tools.Tool exactly so we verify
// compile-time and runtime compatibility without adding any external dependency.
type lcTool interface {
	Name() string
	Description() string
	Call(ctx context.Context, input string) (string, error)
}

type extraTool interface {
	lcTool
	ExtraMethod()
}

type mockRequest struct {
	Method string
	Path   string
	Query  string
	Body   map[string]any
}

func newMockClient(t *testing.T, handler func(w http.ResponseWriter, r *http.Request, body map[string]any)) (*wikivectors.Client, *[]mockRequest) {
	t.Helper()
	var (
		mu   sync.Mutex
		reqs []mockRequest
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var decoded map[string]any
		if len(raw) > 0 {
			_ = json.Unmarshal(raw, &decoded)
		}
		mu.Lock()
		reqs = append(reqs, mockRequest{
			Method: r.Method,
			Path:   r.URL.Path,
			Query:  r.URL.RawQuery,
			Body:   decoded,
		})
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		handler(w, r, decoded)
	}))
	t.Cleanup(srv.Close)

	client, err := wikivectors.New("wv_test_key",
		wikivectors.WithBaseURL(srv.URL),
		wikivectors.WithMaxRetries(0),
	)
	if err != nil {
		t.Fatalf("wikivectors.New: %v", err)
	}
	return client, &reqs
}

func TestToolInterfaceCompatibility(t *testing.T) {
	client, _ := newMockClient(t, func(w http.ResponseWriter, r *http.Request, _ map[string]any) {
		_, _ = w.Write([]byte(`{}`))
	})

	// Individual constructors return *WikiTool, which satisfies lcTool directly.
	var _ lcTool = mustTool(t, langchaingo.NewSearchTool)(client)
	var _ lcTool = mustTool(t, langchaingo.NewGetPagesTool)(client)
	var _ lcTool = mustTool(t, langchaingo.NewAnswerTool)(client)
	var _ lcTool = mustTool(t, langchaingo.NewCheckClaimsTool)(client)
	var _ lcTool = mustTool(t, langchaingo.NewGetPageFactsTool)(client)

	all, err := langchaingo.NewTools(client)
	if err != nil {
		t.Fatalf("NewTools: %v", err)
	}
	wantNames := []string{
		langchaingo.ToolSearchWikipedia,
		langchaingo.ToolGetWikipediaPages,
		langchaingo.ToolAnswerWikipediaQuestion,
		langchaingo.ToolCheckWikipediaClaims,
		langchaingo.ToolGetWikipediaPageFacts,
	}
	if len(all) != len(wantNames) {
		t.Fatalf("got %d tools, want %d", len(all), len(wantNames))
	}
	for i, tool := range all {
		if tool.Name() != wantNames[i] {
			t.Errorf("tool[%d].Name() = %q, want %q", i, tool.Name(), wantNames[i])
		}
		if strings.TrimSpace(tool.Description()) == "" {
			t.Errorf("tool[%d] (%s) has empty description", i, tool.Name())
		}
	}

	// Generic typed conversion to github.com/tmc/langchaingo/tools.Tool.
	converted, err := langchaingo.As[lcTool](all)
	if err != nil {
		t.Fatalf("As[lcTool]: %v", err)
	}
	if len(converted) != len(wantNames) {
		t.Fatalf("As[lcTool] len = %d, want %d", len(converted), len(wantNames))
	}

	direct, err := langchaingo.NewToolsFor[lcTool](client, langchaingo.WithOnly(langchaingo.ToolSearchWikipedia, langchaingo.ToolAnswerWikipediaQuestion))
	if err != nil {
		t.Fatalf("NewToolsFor[lcTool]: %v", err)
	}
	if len(direct) != 2 || direct[0].Name() != langchaingo.ToolSearchWikipedia || direct[1].Name() != langchaingo.ToolAnswerWikipediaQuestion {
		t.Fatalf("unexpected subset: %+v", direct)
	}

	// Incompatible target interface returns a clean error instead of panicking.
	if _, err := langchaingo.As[extraTool](all); err == nil {
		t.Fatal("expected error converting to extraTool, got nil")
	}
	if _, err := langchaingo.NewToolsFor[extraTool](client); err == nil {
		t.Fatal("expected error from NewToolsFor[extraTool], got nil")
	}
}

func mustTool(t *testing.T, fn func(*wikivectors.Client, ...langchaingo.Option) (*langchaingo.WikiTool, error)) func(*wikivectors.Client) *langchaingo.WikiTool {
	t.Helper()
	return func(c *wikivectors.Client) *langchaingo.WikiTool {
		t.Helper()
		tool, err := fn(c)
		if err != nil {
			t.Fatalf("tool constructor failed: %v", err)
		}
		return tool
	}
}

func TestWithOptionsAndValidation(t *testing.T) {
	client, _ := newMockClient(t, func(w http.ResponseWriter, r *http.Request, _ map[string]any) {
		_, _ = w.Write([]byte(`{}`))
	})

	if _, err := langchaingo.NewTools(client, langchaingo.WithOnly("not_a_real_tool")); err == nil {
		t.Fatal("expected error for unknown tool name")
	}

	// WithClientOptions works when client is nil (reads WIKIVECTORS_KEY from env).
	t.Setenv("WIKIVECTORS_KEY", "wv_test_from_env")
	toolsFromEnv, err := langchaingo.NewTools(nil, langchaingo.WithClientOptions(
		wikivectors.WithBaseURL("http://127.0.0.1:1"),
	))
	if err != nil {
		t.Fatalf("NewTools(nil, WithClientOptions): %v", err)
	}
	if len(toolsFromEnv) != 5 {
		t.Fatalf("got %d tools, want 5", len(toolsFromEnv))
	}
}

func TestSearchToolInputs(t *testing.T) {
	client, reqs := newMockClient(t, func(w http.ResponseWriter, r *http.Request, _ map[string]any) {
		_, _ = w.Write([]byte(`{
			"results": [{
				"title": "Ada Lovelace",
				"section": "Early life",
				"text": "Augusta Ada King was born in 1815.",
				"url": "https://en.wikipedia.org/wiki/Ada_Lovelace",
				"permalink": "https://en.wikipedia.org/w/index.php?oldid=123",
				"revision_id": 123
			}]
		}`))
	})

	tool, err := langchaingo.NewSearchTool(client, langchaingo.WithLimit(3))
	if err != nil {
		t.Fatalf("NewSearchTool: %v", err)
	}

	ctx := context.Background()

	// 1) Plain text query
	out, err := tool.Call(ctx, "When was Ada Lovelace born?")
	if err != nil {
		t.Fatalf("plain text Call: %v", err)
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(out), &parsed); err != nil {
		t.Fatalf("output not JSON: %v (%s)", err, out)
	}
	if !strings.Contains(out, "CC BY-SA 4.0") || !strings.Contains(out, "oldid=123") {
		t.Errorf("expected citation and license in output: %s", out)
	}
	if (*reqs)[0].Path != "/v1/search" || (*reqs)[0].Body["query"] != "When was Ada Lovelace born?" || (*reqs)[0].Body["limit"] != float64(3) {
		t.Errorf("unexpected search request: %+v", (*reqs)[0])
	}

	// 2) ReAct quoted string literal
	if _, err := tool.Call(ctx, `"Ada Lovelace"`); err != nil {
		t.Fatalf("quoted Call: %v", err)
	}
	if (*reqs)[1].Body["query"] != "Ada Lovelace" {
		t.Errorf("expected unquoted query, got %v", (*reqs)[1].Body["query"])
	}

	// 3) JSON object with custom limit
	if _, err := tool.Call(ctx, `{"query":"Charles Babbage","limit":2}`); err != nil {
		t.Fatalf("JSON Call: %v", err)
	}
	if (*reqs)[2].Body["query"] != "Charles Babbage" || (*reqs)[2].Body["limit"] != float64(2) {
		t.Errorf("unexpected JSON search request: %+v", (*reqs)[2])
	}

	// 4) Empty input fails without calling server
	before := len(*reqs)
	if _, err := tool.Call(ctx, "   "); err == nil {
		t.Fatal("expected error for empty search input")
	}
	if len(*reqs) != before {
		t.Fatalf("empty input should not hit server")
	}
}

func TestGetPagesToolInputs(t *testing.T) {
	client, reqs := newMockClient(t, func(w http.ResponseWriter, r *http.Request, _ map[string]any) {
		_, _ = w.Write([]byte(`{
			"pages": [{
				"found": true,
				"title": "Paris, Texas",
				"text": "Paris is a city in Lamar County, Texas.",
				"url": "https://en.wikipedia.org/wiki/Paris,_Texas"
			}]
		}`))
	})

	tool, err := langchaingo.NewGetPagesTool(client)
	if err != nil {
		t.Fatalf("NewGetPagesTool: %v", err)
	}
	ctx := context.Background()

	// Comma inside title must NOT split "Paris, Texas".
	if _, err := tool.Call(ctx, "Paris, Texas"); err != nil {
		t.Fatalf("comma title Call: %v", err)
	}
	gotTitles := (*reqs)[0].Body["titles"].([]any)
	if len(gotTitles) != 1 || gotTitles[0] != "Paris, Texas" {
		t.Fatalf("comma title got split: %+v", gotTitles)
	}

	// Newline or pipe separated titles
	if _, err := tool.Call(ctx, "Ada Lovelace | JFK"); err != nil {
		t.Fatalf("pipe Call: %v", err)
	}
	gotTitles = (*reqs)[1].Body["titles"].([]any)
	if len(gotTitles) != 2 || gotTitles[0] != "Ada Lovelace" || gotTitles[1] != "JFK" {
		t.Fatalf("pipe titles mismatch: %+v", gotTitles)
	}

	if _, err := tool.Call(ctx, "Ada Lovelace\nCharles Babbage"); err != nil {
		t.Fatalf("newline Call: %v", err)
	}
	gotTitles = (*reqs)[2].Body["titles"].([]any)
	if len(gotTitles) != 2 || gotTitles[0] != "Ada Lovelace" || gotTitles[1] != "Charles Babbage" {
		t.Fatalf("newline titles mismatch: %+v", gotTitles)
	}

	// JSON array
	if _, err := tool.Call(ctx, `["Tokyo","London"]`); err != nil {
		t.Fatalf("JSON array Call: %v", err)
	}
	gotTitles = (*reqs)[3].Body["titles"].([]any)
	if len(gotTitles) != 2 || gotTitles[0] != "Tokyo" || gotTitles[1] != "London" {
		t.Fatalf("JSON array titles mismatch: %+v", gotTitles)
	}

	// JSON object with singular "title" alias
	if _, err := tool.Call(ctx, `{"title":"Tokyo"}`); err != nil {
		t.Fatalf("JSON singular title Call: %v", err)
	}
	gotTitles = (*reqs)[4].Body["titles"].([]any)
	if len(gotTitles) != 1 || gotTitles[0] != "Tokyo" {
		t.Fatalf("JSON singular title mismatch: %+v", gotTitles)
	}
}

func TestAnswerToolInputs(t *testing.T) {
	client, reqs := newMockClient(t, func(w http.ResponseWriter, r *http.Request, _ map[string]any) {
		_, _ = w.Write([]byte(`{
			"answered": true,
			"answer": "Ada Lovelace was born on 10 December 1815.",
			"sources": [{"title":"Ada Lovelace","url":"https://en.wikipedia.org/wiki/Ada_Lovelace","permalink":"https://en.wikipedia.org/w/index.php?oldid=123"}]
		}`))
	})

	tool, err := langchaingo.NewAnswerTool(client)
	if err != nil {
		t.Fatalf("NewAnswerTool: %v", err)
	}
	ctx := context.Background()

	out, err := tool.Call(ctx, "When was Ada Lovelace born?")
	if err != nil {
		t.Fatalf("plain text Answer: %v", err)
	}
	if !strings.Contains(out, "10 December 1815") {
		t.Fatalf("unexpected answer output: %s", out)
	}
	if (*reqs)[0].Path != "/v1/answer" || (*reqs)[0].Body["query"] != "When was Ada Lovelace born?" {
		t.Errorf("unexpected answer request: %+v", (*reqs)[0])
	}

	// JSON with "query" alias normalized to "question" for tools.CallJSON -> /v1/answer body "query"
	if _, err := tool.Call(ctx, `{"query":"Who invented the telephone?"}`); err != nil {
		t.Fatalf("JSON query alias Answer: %v", err)
	}
	if (*reqs)[1].Body["query"] != "Who invented the telephone?" {
		t.Errorf("expected query sent to /v1/answer, got %+v", (*reqs)[1].Body)
	}
}

func TestCheckClaimsToolInputs(t *testing.T) {
	client, reqs := newMockClient(t, func(w http.ResponseWriter, r *http.Request, _ map[string]any) {
		_, _ = w.Write([]byte(`{
			"answered": 2,
			"checks": [
				{"name":"check_1","question":"Is Ada Lovelace alive?","type":"yes_no","answered":true,"value":false,"sources":[]},
				{"name":"check_2","question":"Is Mount Everest in Asia?","type":"yes_no","answered":true,"value":true,"sources":[]}
			]
		}`))
	})

	tool, err := langchaingo.NewCheckClaimsTool(client)
	if err != nil {
		t.Fatalf("NewCheckClaimsTool: %v", err)
	}
	ctx := context.Background()

	// 1) Plain newline bullets
	out, err := tool.Call(ctx, "- Is Ada Lovelace alive?\n2. Is Mount Everest in Asia?")
	if err != nil {
		t.Fatalf("plain checks Call: %v", err)
	}
	if !strings.Contains(out, `"answered":2`) {
		t.Fatalf("unexpected checks output: %s", out)
	}
	sentChecks := (*reqs)[0].Body["checks"].([]any)
	if len(sentChecks) != 2 {
		t.Fatalf("got %d checks, want 2", len(sentChecks))
	}
	c0 := sentChecks[0].(map[string]any)
	c1 := sentChecks[1].(map[string]any)
	if c0["question"] != "Is Ada Lovelace alive?" || c1["question"] != "Is Mount Everest in Asia?" {
		t.Fatalf("bullet stripping failed: %+v %+v", c0, c1)
	}

	// 2) JSON array of check objects
	if _, err := tool.Call(ctx, `[{"name":"born","question":"In what year was Ada Lovelace born?","type":"number"}]`); err != nil {
		t.Fatalf("JSON array checks Call: %v", err)
	}
	sentChecks = (*reqs)[1].Body["checks"].([]any)
	if len(sentChecks) != 1 || sentChecks[0].(map[string]any)["type"] != "number" {
		t.Fatalf("JSON array check mismatch: %+v", sentChecks)
	}

	// 3) JSON object with string checks + default type
	if _, err := tool.Call(ctx, `{"checks":["Is Tokyo in Japan?"],"type":"yes_no"}`); err != nil {
		t.Fatalf("JSON object checks Call: %v", err)
	}
	sentChecks = (*reqs)[2].Body["checks"].([]any)
	if len(sentChecks) != 1 || sentChecks[0].(map[string]any)["question"] != "Is Tokyo in Japan?" {
		t.Fatalf("JSON object string check mismatch: %+v", sentChecks)
	}

	// 4) More than 10 lines returns error without hitting server
	before := len(*reqs)
	many := strings.Repeat("Claim line?\n", 11)
	if _, err := tool.Call(ctx, many); err == nil {
		t.Fatal("expected error for >10 claims")
	}
	if len(*reqs) != before {
		t.Fatal(">10 claims should not hit server")
	}
}

func TestGetPageFactsToolInputs(t *testing.T) {
	client, reqs := newMockClient(t, func(w http.ResponseWriter, r *http.Request, _ map[string]any) {
		_, _ = w.Write([]byte(`{
			"found": true,
			"title": "Tokyo",
			"url": "https://en.wikipedia.org/wiki/Tokyo",
			"infobox": {"type":"settlement","facts":[{"label":"Population","value":"14,094,034"}]}
		}`))
	})

	tool, err := langchaingo.NewGetPageFactsTool(client)
	if err != nil {
		t.Fatalf("NewGetPageFactsTool: %v", err)
	}
	ctx := context.Background()

	out, err := tool.Call(ctx, "Tokyo")
	if err != nil {
		t.Fatalf("plain facts Call: %v", err)
	}
	if !strings.Contains(out, "14,094,034") {
		t.Fatalf("unexpected facts output: %s", out)
	}
	if (*reqs)[0].Path != "/v1/pages/Tokyo/facts" {
		t.Errorf("unexpected facts path: %+v", (*reqs)[0])
	}

	// JSON with as_of and "page" alias
	if _, err := tool.Call(ctx, `{"page":"Tokyo","as_of":"2020-06-01"}`); err != nil {
		t.Fatalf("JSON facts Call: %v", err)
	}
	if (*reqs)[1].Path != "/v1/pages/Tokyo/facts" || !strings.Contains((*reqs)[1].Query, "as_of=2020-06-01") {
		t.Errorf("unexpected facts as_of request: %+v", (*reqs)[1])
	}
}

func TestConcurrentCalls(t *testing.T) {
	client, _ := newMockClient(t, func(w http.ResponseWriter, r *http.Request, _ map[string]any) {
		_, _ = w.Write([]byte(`{"results":[{"title":"Ada Lovelace","text":"1815"}]}`))
	})

	tool, err := langchaingo.NewSearchTool(client)
	if err != nil {
		t.Fatalf("NewSearchTool: %v", err)
	}

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := tool.Call(context.Background(), "Ada Lovelace"); err != nil {
				t.Errorf("concurrent Call failed: %v", err)
			}
		}()
	}
	wg.Wait()
}
