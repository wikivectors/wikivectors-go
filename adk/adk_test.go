package adk_test

import (
	"context"
	"encoding/json"
	"iter"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"
	wikivectors "github.com/wikivectors/wikivectors-go"
	wvadk "github.com/wikivectors/wikivectors-go/adk"
	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/agent/llmagent"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/runner"
	"google.golang.org/adk/v2/session"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/genai"
)

type declarer interface {
	Declaration() *genai.FunctionDeclaration
}

func newTestClient(t *testing.T, serverURL string) *wikivectors.Client {
	t.Helper()
	c, err := wikivectors.New("wv_test_key", wikivectors.WithBaseURL(serverURL))
	if err != nil {
		t.Fatalf("wikivectors.New: %v", err)
	}
	return c
}

func TestNewToolsetAndOptions(t *testing.T) {
	wantAll := []string{
		wvadk.ToolSearchWikipedia,
		wvadk.ToolGetWikipediaPages,
		wvadk.ToolAnswerWikipediaQuestion,
		wvadk.ToolCheckWikipediaClaims,
		wvadk.ToolGetWikipediaPageFacts,
	}
	if got := wvadk.ToolNames(); !reflect.DeepEqual(got, wantAll) {
		t.Fatalf("ToolNames() = %v, want %v", got, wantAll)
	}

	c := newTestClient(t, "http://127.0.0.1:1")
	ts, err := wvadk.NewToolset(c)
	if err != nil {
		t.Fatalf("NewToolset: %v", err)
	}
	if ts.Name() != wvadk.DefaultToolsetName {
		t.Fatalf("Name() = %q, want %q", ts.Name(), wvadk.DefaultToolsetName)
	}
	if !reflect.DeepEqual(ts.Names(), wantAll) {
		t.Fatalf("Names() = %v, want %v", ts.Names(), wantAll)
	}

	gotTools, err := ts.Tools(nil)
	if err != nil {
		t.Fatalf("Tools(nil): %v", err)
	}
	if len(gotTools) != 5 {
		t.Fatalf("len(Tools) = %d, want 5", len(gotTools))
	}
	for i, tl := range gotTools {
		if tl.Name() != wantAll[i] {
			t.Errorf("tool[%d].Name() = %q, want %q", i, tl.Name(), wantAll[i])
		}
		if tl.Description() == "" {
			t.Errorf("tool[%d].Description() is empty", i)
		}
		if tl.IsLongRunning() {
			t.Errorf("tool[%d].IsLongRunning() = true, want false", i)
		}
	}

	// Mutating the slice returned by Tools must not mutate the toolset.
	gotTools[0] = nil
	again, err := ts.Tools(nil)
	if err != nil || again[0] == nil {
		t.Fatalf("mutating returned slice affected Toolset state")
	}

	// Custom name, WithOnly ordering, and WithLimit clamping.
	subset, err := wvadk.NewToolset(
		c,
		wvadk.WithToolsetName("wiki_subset"),
		wvadk.WithLimit(3),
		wvadk.WithOnly(wvadk.ToolGetWikipediaPageFacts, wvadk.ToolSearchWikipedia),
	)
	if err != nil {
		t.Fatalf("NewToolset subset: %v", err)
	}
	if subset.Name() != "wiki_subset" {
		t.Fatalf("subset.Name() = %q, want wiki_subset", subset.Name())
	}
	wantSub := []string{wvadk.ToolGetWikipediaPageFacts, wvadk.ToolSearchWikipedia}
	if !reflect.DeepEqual(subset.Names(), wantSub) {
		t.Fatalf("subset.Names() = %v, want %v", subset.Names(), wantSub)
	}

	// Unknown tool name must fail eagerly.
	if _, err := wvadk.NewToolset(c, wvadk.WithOnly("not_a_real_tool")); err == nil {
		t.Fatalf("expected error for unknown tool name")
	}

	// Nil client without WIKIVECTORS_KEY must fail cleanly.
	t.Setenv("WIKIVECTORS_KEY", "")
	t.Setenv("WIKIVECTORS_API_KEY", "")
	if _, err := wvadk.NewToolset(nil); err == nil {
		t.Fatalf("expected error with nil client and empty WIKIVECTORS_KEY")
	}
	// Nil client with WIKIVECTORS_KEY succeeds.
	t.Setenv("WIKIVECTORS_KEY", "wv_env_key")
	envTools, err := wvadk.NewTools(nil, wvadk.WithClientOptions(wikivectors.WithBaseURL("http://127.0.0.1:1")))
	if err != nil {
		t.Fatalf("NewTools(nil) with env key: %v", err)
	}
	if len(envTools) != 5 {
		t.Fatalf("len(envTools) = %d, want 5", len(envTools))
	}
}

func TestSingleToolConstructors(t *testing.T) {
	c := newTestClient(t, "http://127.0.0.1:1")
	cases := []struct {
		want string
		fn   func(*wikivectors.Client, ...wvadk.Option) (tool.Tool, error)
	}{
		{wvadk.ToolSearchWikipedia, wvadk.NewSearchTool},
		{wvadk.ToolGetWikipediaPages, wvadk.NewPagesTool},
		{wvadk.ToolAnswerWikipediaQuestion, wvadk.NewAnswerTool},
		{wvadk.ToolCheckWikipediaClaims, wvadk.NewChecksTool},
		{wvadk.ToolGetWikipediaPageFacts, wvadk.NewFactsTool},
	}
	for _, tc := range cases {
		tl, err := tc.fn(c)
		if err != nil {
			t.Fatalf("%s constructor: %v", tc.want, err)
		}
		if tl.Name() != tc.want {
			t.Fatalf("got name %q, want %q", tl.Name(), tc.want)
		}
	}
}

func TestToolDeclarationsAndSchemas(t *testing.T) {
	c := newTestClient(t, "http://127.0.0.1:1")
	list, err := wvadk.NewTools(c, wvadk.WithLimit(3))
	if err != nil {
		t.Fatalf("NewTools: %v", err)
	}

	for _, tl := range list {
		d, ok := tl.(declarer)
		if !ok {
			t.Fatalf("tool %q does not implement Declaration()", tl.Name())
		}
		decl := d.Declaration()
		if decl == nil {
			t.Fatalf("tool %q returned nil declaration", tl.Name())
		}
		if decl.Name != tl.Name() {
			t.Errorf("decl.Name = %q, want %q", decl.Name, tl.Name())
		}
		s, ok := decl.ParametersJsonSchema.(*jsonschema.Schema)
		if !ok || s == nil {
			t.Fatalf("tool %q ParametersJsonSchema is %T, want *jsonschema.Schema", tl.Name(), decl.ParametersJsonSchema)
		}
		if s.Type != "object" {
			t.Errorf("tool %q schema type = %q, want object", tl.Name(), s.Type)
		}
		if len(s.Required) == 0 {
			t.Errorf("tool %q schema has no required fields", tl.Name())
		}
		if tl.Name() == wvadk.ToolSearchWikipedia {
			lim := s.Properties["limit"]
			if lim == nil || lim.Minimum == nil || *lim.Minimum != 1 || lim.Maximum == nil || *lim.Maximum != 10 {
				t.Errorf("search_wikipedia limit bounds lost: %+v", lim)
			}
			if !strings.Contains(lim.Description, "default 3") {
				t.Errorf("search_wikipedia limit description = %q, want default 3", lim.Description)
			}
		}
		if tl.Name() == wvadk.ToolCheckWikipediaClaims {
			checks := s.Properties["checks"]
			if checks == nil || checks.Items == nil {
				t.Fatalf("check_wikipedia_claims missing checks.items schema")
			}
			typ := checks.Items.Properties["type"]
			if typ == nil || len(typ.Enum) != 4 {
				t.Errorf("check_wikipedia_claims type enum = %v, want 4 values", typ)
			}
		}
	}
}

type scriptLLM struct {
	mu       sync.Mutex
	turns    []*genai.Content
	callIdx  int
	requests []*model.LLMRequest
}

func (s *scriptLLM) Name() string { return "fake-llm" }

func (s *scriptLLM) Capabilities() model.Capabilities { return model.Capabilities{} }

func (s *scriptLLM) GenerateContent(_ context.Context, req *model.LLMRequest, _ bool) iter.Seq2[*model.LLMResponse, error] {
	return func(yield func(*model.LLMResponse, error) bool) {
		s.mu.Lock()
		s.requests = append(s.requests, req)
		idx := s.callIdx
		s.callIdx++
		var content *genai.Content
		if idx < len(s.turns) {
			content = s.turns[idx]
		} else {
			content = genai.NewContentFromText("done", genai.RoleModel)
		}
		s.mu.Unlock()

		yield(&model.LLMResponse{
			Content:      content,
			TurnComplete: true,
		}, nil)
	}
}

func TestAllFiveToolsEndToEndWithRunner(t *testing.T) {
	var (
		mu       sync.Mutex
		hitPaths []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer wv_test_key" {
			t.Errorf("Authorization header = %q, want Bearer wv_test_key", got)
		}
		mu.Lock()
		hitPaths = append(hitPaths, r.Method+" "+r.URL.RequestURI())
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/search":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["query"] != "Ada Lovelace" {
				t.Errorf("search query = %v", body["query"])
			}
			if body["limit"] != float64(3) {
				t.Errorf("search default limit = %v, want 3", body["limit"])
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"results": []map[string]any{{
					"title":       "Ada Lovelace",
					"section":     "Lead",
					"text":        "Augusta Ada King, Countess of Lovelace was an English mathematician.",
					"url":         "https://en.wikipedia.org/wiki/Ada_Lovelace",
					"permalink":   "https://en.wikipedia.org/w/index.php?oldid=123456",
					"revision_id": 123456,
				}},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/pages":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"pages": []map[string]any{{
					"found":       true,
					"title":       "Ada Lovelace",
					"description": "English mathematician and writer (1815–1852)",
					"text":        "Ada Lovelace worked on Babbage's Analytical Engine.",
					"url":         "https://en.wikipedia.org/wiki/Ada_Lovelace",
					"permalink":   "https://en.wikipedia.org/w/index.php?oldid=123456",
					"revision_id": 123456,
				}},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/answer":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if _, hasChecks := body["checks"]; hasChecks {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"answered": 1,
					"checks": []map[string]any{{
						"name":     "born",
						"question": "What year was Ada Lovelace born?",
						"answered": true,
						"type":     "number",
						"value":    1815,
						"answer":   "1815",
						"sources": []map[string]any{{
							"ref":         1,
							"title":       "Ada Lovelace",
							"permalink":   "https://en.wikipedia.org/w/index.php?oldid=123456",
							"revision_id": 123456,
						}},
					}},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"answered": true,
				"answer":   "Ada Lovelace was born on 10 December 1815.",
				"sources": []map[string]any{{
					"title":       "Ada Lovelace",
					"url":         "https://en.wikipedia.org/wiki/Ada_Lovelace",
					"permalink":   "https://en.wikipedia.org/w/index.php?oldid=123456",
					"revision_id": 123456,
				}},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/pages/Ada Lovelace/facts":
			if got := r.URL.Query().Get("as_of"); got != "2026-01-01" {
				t.Errorf("facts as_of = %q, want 2026-01-01", got)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"found":       true,
				"status":      "ok",
				"title":       "Ada Lovelace",
				"url":         "https://en.wikipedia.org/wiki/Ada_Lovelace",
				"permalink":   "https://en.wikipedia.org/w/index.php?oldid=123456",
				"revision_id": 123456,
				"infobox": map[string]any{
					"type": "scientist",
					"facts": []map[string]any{{
						"label": "Born",
						"value": "10 December 1815",
					}},
				},
			})
		default:
			http.Error(w, "unexpected path "+r.URL.Path, http.StatusNotFound)
		}
	}))
	defer srv.Close()

	llm := &scriptLLM{
		turns: []*genai.Content{
			{
				Role: genai.RoleModel,
				Parts: []*genai.Part{
					genai.NewPartFromFunctionCall(wvadk.ToolSearchWikipedia, map[string]any{"query": "Ada Lovelace"}),
					genai.NewPartFromFunctionCall(wvadk.ToolGetWikipediaPages, map[string]any{"titles": []any{"Ada Lovelace"}}),
					genai.NewPartFromFunctionCall(wvadk.ToolAnswerWikipediaQuestion, map[string]any{"question": "When was Ada Lovelace born?"}),
					genai.NewPartFromFunctionCall(wvadk.ToolCheckWikipediaClaims, map[string]any{
						"checks": []any{
							map[string]any{"name": "born", "question": "What year was Ada Lovelace born?", "type": "number"},
						},
					}),
					genai.NewPartFromFunctionCall(wvadk.ToolGetWikipediaPageFacts, map[string]any{"title": "Ada Lovelace", "as_of": "2026-01-01"}),
				},
			},
			genai.NewContentFromText("Ada Lovelace was born on 10 December 1815 (CC BY-SA 4.0).", genai.RoleModel),
		},
	}

	ts, err := wvadk.NewToolset(newTestClient(t, srv.URL), wvadk.WithLimit(3))
	if err != nil {
		t.Fatalf("NewToolset: %v", err)
	}

	ag, err := llmagent.New(llmagent.Config{
		Name:        "wiki_researcher",
		Description: "Wikipedia researcher",
		Model:       llm,
		Toolsets:    []tool.Toolset{ts},
	})
	if err != nil {
		t.Fatalf("llmagent.New: %v", err)
	}

	r, err := runner.New(runner.Config{
		AppName:           "wikivectors-adk-test",
		Agent:             ag,
		SessionService:    session.InMemoryService(),
		AutoCreateSession: true,
	})
	if err != nil {
		t.Fatalf("runner.New: %v", err)
	}

	var (
		responsesByTool = map[string]map[string]any{}
		finalText       string
	)
	for ev, err := range r.Run(
		context.Background(),
		"user-1",
		"sess-1",
		genai.NewContentFromText("Tell me about Ada Lovelace.", genai.RoleUser),
		agent.RunConfig{},
	) {
		if err != nil {
			t.Fatalf("runner.Run error: %v", err)
		}
		if ev == nil || ev.Content == nil {
			continue
		}
		for _, p := range ev.Content.Parts {
			if p.FunctionResponse != nil {
				responsesByTool[p.FunctionResponse.Name] = p.FunctionResponse.Response
			}
			if p.Text != "" && ev.Author == "wiki_researcher" {
				finalText += p.Text
			}
		}
	}

	// Verify ADK packed all 5 declarations into the first model request.
	if len(llm.requests) < 2 {
		t.Fatalf("expected at least 2 LLM turns, got %d", len(llm.requests))
	}
	var declNames []string
	for _, gt := range llm.requests[0].Config.Tools {
		for _, fd := range gt.FunctionDeclarations {
			declNames = append(declNames, fd.Name)
		}
	}
	if !reflect.DeepEqual(declNames, wvadk.ToolNames()) {
		t.Fatalf("packed FunctionDeclarations = %v, want %v", declNames, wvadk.ToolNames())
	}

	// Verify every tool executed and returned compact unwrapped maps with license.
	for _, name := range wvadk.ToolNames() {
		resp, ok := responsesByTool[name]
		if !ok {
			t.Fatalf("missing FunctionResponse for %s", name)
		}
		if _, wrapped := resp["result"]; wrapped {
			t.Errorf("%s response was unexpectedly wrapped in {\"result\": ...}: %v", name, resp)
		}
		if lic, _ := resp["license"].(string); !strings.Contains(lic, "CC BY-SA 4.0") {
			t.Errorf("%s missing license note: %v", name, resp)
		}
	}
	if checks, ok := responsesByTool[wvadk.ToolCheckWikipediaClaims]["checks"].([]any); !ok || len(checks) != 1 {
		t.Fatalf("unexpected checks response: %v", responsesByTool[wvadk.ToolCheckWikipediaClaims])
	}
	if infobox, ok := responsesByTool[wvadk.ToolGetWikipediaPageFacts]["infobox"].(map[string]any); !ok {
		t.Fatalf("unexpected facts response: %v", responsesByTool[wvadk.ToolGetWikipediaPageFacts])
	} else if facts, ok := infobox["facts"].([]any); !ok || len(facts) != 1 {
		t.Fatalf("unexpected infobox.facts: %v", infobox)
	}
	if !strings.Contains(finalText, "1815") {
		t.Fatalf("finalText = %q, want mention of 1815", finalText)
	}
	if len(hitPaths) != 5 {
		t.Fatalf("expected 5 HTTP calls, got %d: %v", len(hitPaths), hitPaths)
	}
}

func TestRequireConfirmationBlocksExecution(t *testing.T) {
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		http.Error(w, "should not be called before confirmation", http.StatusInternalServerError)
	}))
	defer srv.Close()

	llm := &scriptLLM{
		turns: []*genai.Content{
			{
				Role: genai.RoleModel,
				Parts: []*genai.Part{
					genai.NewPartFromFunctionCall(wvadk.ToolSearchWikipedia, map[string]any{"query": "Ada Lovelace"}),
				},
			},
		},
	}

	searchTool, err := wvadk.NewSearchTool(newTestClient(t, srv.URL), wvadk.WithRequireConfirmation(true))
	if err != nil {
		t.Fatalf("NewSearchTool: %v", err)
	}
	ag, err := llmagent.New(llmagent.Config{
		Name:  "confirm_agent",
		Model: llm,
		Tools: []tool.Tool{searchTool},
	})
	if err != nil {
		t.Fatalf("llmagent.New: %v", err)
	}
	r, err := runner.New(runner.Config{
		AppName:           "confirm-test",
		Agent:             ag,
		SessionService:    session.InMemoryService(),
		AutoCreateSession: true,
	})
	if err != nil {
		t.Fatalf("runner.New: %v", err)
	}

	gotConfirmationRequest := false
	for ev, err := range r.Run(
		context.Background(),
		"user-1",
		"sess-confirm",
		genai.NewContentFromText("Search Ada Lovelace", genai.RoleUser),
		agent.RunConfig{},
	) {
		if err != nil {
			t.Fatalf("runner.Run error: %v", err)
		}
		if ev != nil && len(ev.Actions.RequestedToolConfirmations) > 0 {
			gotConfirmationRequest = true
		}
	}
	if !gotConfirmationRequest {
		t.Fatalf("expected ADK confirmation request event when WithRequireConfirmation(true)")
	}
	if called {
		t.Fatalf("HTTP server was called despite RequireConfirmation(true)")
	}
}

func TestConcurrentToolsetUsage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"results": []map[string]any{{
				"title": "Go (programming language)",
				"text":  "Go is a statically typed language.",
				"url":   "https://en.wikipedia.org/wiki/Go_(programming_language)",
			}},
		})
	}))
	defer srv.Close()

	ts, err := wvadk.NewToolset(newTestClient(t, srv.URL), wvadk.WithOnly(wvadk.ToolSearchWikipedia))
	if err != nil {
		t.Fatalf("NewToolset: %v", err)
	}

	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			llm := &scriptLLM{
				turns: []*genai.Content{
					{
						Role: genai.RoleModel,
						Parts: []*genai.Part{
							genai.NewPartFromFunctionCall(wvadk.ToolSearchWikipedia, map[string]any{"query": "Go"}),
						},
					},
					genai.NewContentFromText("ok", genai.RoleModel),
				},
			}
			ag, err := llmagent.New(llmagent.Config{
				Name:     "worker",
				Model:    llm,
				Toolsets: []tool.Toolset{ts},
			})
			if err != nil {
				t.Errorf("llmagent.New: %v", err)
				return
			}
			r, err := runner.New(runner.Config{
				AppName:           "race-test",
				Agent:             ag,
				SessionService:    session.InMemoryService(),
				AutoCreateSession: true,
			})
			if err != nil {
				t.Errorf("runner.New: %v", err)
				return
			}
			for _, err := range r.Run(
				context.Background(),
				"u",
				"s",
				genai.NewContentFromText("Go", genai.RoleUser),
				agent.RunConfig{},
			) {
				if err != nil {
					t.Errorf("run %d: %v", idx, err)
				}
			}
		}(i)
	}
	wg.Wait()
}
