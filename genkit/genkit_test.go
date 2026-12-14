package genkit_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/firebase/genkit/go/ai"
	"github.com/firebase/genkit/go/genkit"
	wikivectors "github.com/wikivectors/wikivectors-go"
	wvgenkit "github.com/wikivectors/wikivectors-go/genkit"
)

type reqBodyKey struct{}

type recordedReq struct {
	Method string
	Path   string
	Query  string
	Body   map[string]any
}

func newMockWikiVectors(t *testing.T, handler http.HandlerFunc) (*wikivectors.Client, *[]recordedReq, *sync.Mutex) {
	t.Helper()
	var (
		mu   sync.Mutex
		reqs []recordedReq
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if r.Body != nil {
			_ = json.NewDecoder(r.Body).Decode(&body)
		}
		mu.Lock()
		reqs = append(reqs, recordedReq{
			Method: r.Method,
			Path:   r.URL.Path,
			Query:  r.URL.RawQuery,
			Body:   body,
		})
		mu.Unlock()
		handler(w, r.WithContext(context.WithValue(r.Context(), reqBodyKey{}, body)))
	}))
	t.Cleanup(srv.Close)

	wv, err := wikivectors.New("wv_test_key", wikivectors.WithBaseURL(srv.URL), wikivectors.WithMaxRetries(0))
	if err != nil {
		t.Fatalf("wikivectors.New: %v", err)
	}
	return wv, &reqs, &mu
}

func standardWikiHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/v1/search":
		_ = json.NewEncoder(w).Encode(map[string]any{
			"query": "Ada Lovelace",
			"results": []map[string]any{
				{
					"passage_id":  101,
					"page_id":     42,
					"title":       "Ada Lovelace",
					"section":     "Lead",
					"text":        "Augusta Ada King, Countess of Lovelace was an English mathematician and writer.",
					"score":       0.93,
					"url":         "https://en.wikipedia.org/wiki/Ada_Lovelace",
					"permalink":   "https://en.wikipedia.org/w/index.php?oldid=12345",
					"revision_id": 12345,
					"revised_at":  "2026-12-10T12:00:00Z",
					"description": "English mathematician and writer (1815–1852)",
					"wikidata_id": "Q7259",
					"attribution": "Wikipedia contributors, CC BY-SA 4.0",
				},
			},
		})
	case r.Method == http.MethodPost && r.URL.Path == "/v1/pages":
		_ = json.NewEncoder(w).Encode(map[string]any{
			"pages": []map[string]any{
				{
					"query":       "Ada Lovelace",
					"found":       true,
					"title":       "Ada Lovelace",
					"description": "English mathematician and writer (1815–1852)",
					"text":        "Augusta Ada King, Countess of Lovelace (1815–1852)...",
					"url":         "https://en.wikipedia.org/wiki/Ada_Lovelace",
					"permalink":   "https://en.wikipedia.org/w/index.php?oldid=12345",
					"revision_id": 12345,
					"revised_at":  "2026-12-10T12:00:00Z",
				},
			},
		})
	case r.Method == http.MethodPost && r.URL.Path == "/v1/answer":
		body, _ := r.Context().Value(reqBodyKey{}).(map[string]any)
		if _, isChecks := body["checks"]; isChecks {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"answered": 1,
				"checks": []map[string]any{
					{
						"name":     "born",
						"question": "What year was Ada Lovelace born?",
						"type":     "number",
						"answered": true,
						"answer":   "1815",
						"value":    1815,
						"sources": []map[string]any{
							{
								"title":       "Ada Lovelace",
								"url":         "https://en.wikipedia.org/wiki/Ada_Lovelace",
								"permalink":   "https://en.wikipedia.org/w/index.php?oldid=12345",
								"revision_id": 12345,
								"text":        "10 December 1815",
							},
						},
					},
				},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"answered": true,
			"answer":   "Ada Lovelace was born on 10 December 1815.",
			"sources": []map[string]any{
				{
					"title":       "Ada Lovelace",
					"section":     "Lead",
					"text":        "Augusta Ada King, Countess of Lovelace (née Byron; 10 December 1815 – 27 November 1852)...",
					"url":         "https://en.wikipedia.org/wiki/Ada_Lovelace",
					"permalink":   "https://en.wikipedia.org/w/index.php?oldid=12345",
					"revision_id": 12345,
				},
			},
		})
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/pages/") && strings.HasSuffix(r.URL.Path, "/facts"):
		_ = json.NewEncoder(w).Encode(map[string]any{
			"found":       true,
			"title":       "Ada Lovelace",
			"description": "English mathematician and writer (1815–1852)",
			"status":      "ok",
			"url":         "https://en.wikipedia.org/wiki/Ada_Lovelace",
			"permalink":   "https://en.wikipedia.org/w/index.php?oldid=12345",
			"revision_id": 12345,
			"revised_at":  "2026-12-10T12:00:00Z",
			"infobox": map[string]any{
				"type": "person",
				"name": "Ada Lovelace",
				"facts": []map[string]any{
					{"label": "Born", "value": "10 December 1815", "date": "1815-12-10"},
				},
			},
		})
	default:
		http.Error(w, "not found", http.StatusNotFound)
	}
}

func TestToolNamesCanonicalOrder(t *testing.T) {
	want := []string{
		wvgenkit.ToolSearchWikipedia,
		wvgenkit.ToolGetWikipediaPages,
		wvgenkit.ToolAnswerWikipediaQuestion,
		wvgenkit.ToolCheckWikipediaClaims,
		wvgenkit.ToolGetWikipediaPageFacts,
	}
	if got := wvgenkit.ToolNames(); !reflect.DeepEqual(got, want) {
		t.Fatalf("ToolNames() = %v, want %v", got, want)
	}
}

func TestRetrieverDirectAndConfigOverrides(t *testing.T) {
	wv, reqs, mu := newMockWikiVectors(t, standardWikiHandler)
	ctx := context.Background()

	ret, err := wvgenkit.NewRetriever(wv, wvgenkit.WithK(4), wvgenkit.WithMaxAgeDays(30))
	if err != nil {
		t.Fatalf("NewRetriever: %v", err)
	}
	if ret.Name() != wvgenkit.RetrieverName {
		t.Fatalf("Name() = %q, want %q", ret.Name(), wvgenkit.RetrieverName)
	}

	g := genkit.Init(ctx)
	resp, err := genkit.Retrieve(ctx, g,
		ai.WithRetriever(ret),
		ai.WithTextDocs("Who was Ada Lovelace?"),
	)
	if err != nil {
		t.Fatalf("genkit.Retrieve: %v", err)
	}
	if len(resp.Documents) != 1 {
		t.Fatalf("len(Documents) = %d, want 1", len(resp.Documents))
	}
	doc := resp.Documents[0]
	if len(doc.Content) != 1 || !strings.Contains(doc.Content[0].Text, "mathematician") {
		t.Fatalf("unexpected doc content: %+v", doc.Content)
	}
	if doc.Metadata["title"] != "Ada Lovelace" {
		t.Fatalf("title = %v, want Ada Lovelace", doc.Metadata["title"])
	}
	if doc.Metadata["url"] != "https://en.wikipedia.org/wiki/Ada_Lovelace" {
		t.Fatalf("url = %v", doc.Metadata["url"])
	}
	if doc.Metadata["license"] != "CC BY-SA 4.0" {
		t.Fatalf("license = %v, want CC BY-SA 4.0", doc.Metadata["license"])
	}
	if doc.Metadata["revision_id"] != int64(12345) {
		t.Fatalf("revision_id = %#v", doc.Metadata["revision_id"])
	}
	if doc.Metadata["wikidata_id"] != "Q7259" {
		t.Fatalf("wikidata_id = %v", doc.Metadata["wikidata_id"])
	}

	mu.Lock()
	firstBody := (*reqs)[0].Body
	mu.Unlock()
	if firstBody["limit"] != float64(4) {
		t.Fatalf("default limit = %v, want 4", firstBody["limit"])
	}
	if firstBody["max_age_days"] != float64(30) {
		t.Fatalf("default max_age_days = %v, want 30", firstBody["max_age_days"])
	}

	// Per-call typed config override (clamped K > 20 -> 20, minMatch, maxAgeDays)
	minMatch := 0.45
	_, err = genkit.Retrieve(ctx, g,
		ai.WithRetriever(ret),
		ai.WithTextDocs("Ada Lovelace"),
		ai.WithConfig(&wvgenkit.RetrieverConfig{
			K:          99,
			MaxAgeDays: 7,
			MinMatch:   &minMatch,
		}),
	)
	if err != nil {
		t.Fatalf("genkit.Retrieve with config: %v", err)
	}
	mu.Lock()
	secondBody := (*reqs)[1].Body
	mu.Unlock()
	if secondBody["limit"] != float64(20) {
		t.Fatalf("clamped limit = %v, want 20", secondBody["limit"])
	}
	if secondBody["max_age_days"] != float64(7) {
		t.Fatalf("override max_age_days = %v, want 7", secondBody["max_age_days"])
	}
	if secondBody["min_match"] != 0.45 {
		t.Fatalf("override min_match = %v, want 0.45", secondBody["min_match"])
	}

	// Per-call map config (as sent by Dev UI / JSON callers)
	_, err = genkit.Retrieve(ctx, g,
		ai.WithRetriever(ret),
		ai.WithTextDocs("Ada Lovelace"),
		ai.WithConfig(map[string]any{"k": 2, "maxAgeDays": 14}),
	)
	if err != nil {
		t.Fatalf("genkit.Retrieve with map config: %v", err)
	}
	mu.Lock()
	thirdBody := (*reqs)[2].Body
	mu.Unlock()
	if thirdBody["limit"] != float64(2) {
		t.Fatalf("map limit = %v, want 2", thirdBody["limit"])
	}
	if thirdBody["max_age_days"] != float64(14) {
		t.Fatalf("map max_age_days = %v, want 14", thirdBody["max_age_days"])
	}
}

func TestRetrieverRejectsEmptyQueryAndPropagatesErrors(t *testing.T) {
	wv, _, _ := newMockWikiVectors(t, func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":"rate limit"}`, http.StatusTooManyRequests)
	})
	ctx := context.Background()
	ret, err := wvgenkit.NewRetriever(wv)
	if err != nil {
		t.Fatalf("NewRetriever: %v", err)
	}

	if _, err := ret.Retrieve(ctx, &ai.RetrieverRequest{Query: ai.DocumentFromText("   ", nil)}); err == nil {
		t.Fatal("expected error for blank query")
	}
	if _, err := ret.Retrieve(ctx, &ai.RetrieverRequest{Query: ai.DocumentFromText("Ada Lovelace", nil)}); err == nil {
		t.Fatal("expected HTTP error propagation")
	}
}

func TestAllFiveToolsRunAndValidate(t *testing.T) {
	wv, reqs, mu := newMockWikiVectors(t, standardWikiHandler)
	ctx := context.Background()

	allTools, err := wvgenkit.NewToolActions(wv, wvgenkit.WithLimit(3))
	if err != nil {
		t.Fatalf("NewToolActions: %v", err)
	}
	if len(allTools) != 5 {
		t.Fatalf("len(allTools) = %d, want 5", len(allTools))
	}

	byName := make(map[string]ai.Tool, len(allTools))
	for _, tl := range allTools {
		def := tl.Definition()
		if def == nil || def.Name == "" || def.Description == "" || len(def.InputSchema) == 0 {
			t.Fatalf("incomplete definition for %s: %+v", tl.Name(), def)
		}
		if strings.Contains(def.Name, "/") {
			t.Fatalf("tool name %q should not contain '/' so OpenAI/Gemini/Ollama accept it", def.Name)
		}
		byName[tl.Name()] = tl
	}

	// 1. search_wikipedia (uses default limit 3)
	out, err := byName[wvgenkit.ToolSearchWikipedia].RunRaw(ctx, map[string]any{"query": "Ada Lovelace"})
	if err != nil {
		t.Fatalf("search_wikipedia: %v", err)
	}
	m := out.(map[string]any)
	if !strings.Contains(m["license"].(string), "CC BY-SA 4.0") {
		t.Fatalf("missing license: %v", m)
	}
	mu.Lock()
	if (*reqs)[0].Body["limit"] != float64(3) {
		mu.Unlock()
		t.Fatalf("search_wikipedia default limit = %v, want 3", (*reqs)[0].Body["limit"])
	}
	mu.Unlock()

	// 2. get_wikipedia_pages
	out, err = byName[wvgenkit.ToolGetWikipediaPages].RunRaw(ctx, map[string]any{"titles": []string{"Ada Lovelace"}})
	if err != nil {
		t.Fatalf("get_wikipedia_pages: %v", err)
	}
	pages := out.(map[string]any)["pages"].([]any)
	if len(pages) != 1 {
		t.Fatalf("pages len = %d, want 1", len(pages))
	}

	// 3. answer_wikipedia_question
	out, err = byName[wvgenkit.ToolAnswerWikipediaQuestion].RunRaw(ctx, map[string]any{"question": "When was Ada Lovelace born?"})
	if err != nil {
		t.Fatalf("answer_wikipedia_question: %v", err)
	}
	if out.(map[string]any)["answered"] != true {
		t.Fatalf("unexpected answer result: %v", out)
	}

	// 4. check_wikipedia_claims
	out, err = byName[wvgenkit.ToolCheckWikipediaClaims].RunRaw(ctx, map[string]any{
		"checks": []map[string]any{
			{"name": "born", "question": "What year was Ada Lovelace born?", "type": "number"},
		},
	})
	if err != nil {
		t.Fatalf("check_wikipedia_claims: %v", err)
	}
	if len(out.(map[string]any)["checks"].([]any)) != 1 {
		t.Fatalf("unexpected checks result: %v", out)
	}

	// 5. get_wikipedia_page_facts
	out, err = byName[wvgenkit.ToolGetWikipediaPageFacts].RunRaw(ctx, map[string]any{
		"title": "Ada Lovelace",
		"as_of": "2026-01-01",
	})
	if err != nil {
		t.Fatalf("get_wikipedia_page_facts: %v", err)
	}
	if out.(map[string]any)["title"] != "Ada Lovelace" {
		t.Fatalf("unexpected facts result: %v", out)
	}
	mu.Lock()
	last := (*reqs)[len(*reqs)-1]
	mu.Unlock()
	if !strings.Contains(last.Query, "as_of=2026-01-01") {
		t.Fatalf("facts query = %q, want as_of=2026-01-01", last.Query)
	}
}

func TestSingleToolConstructorsAndWithOnly(t *testing.T) {
	wv, _, _ := newMockWikiVectors(t, standardWikiHandler)

	subset, err := wvgenkit.NewTools(wv, wvgenkit.WithOnly(wvgenkit.ToolGetWikipediaPageFacts, wvgenkit.ToolSearchWikipedia))
	if err != nil {
		t.Fatalf("NewTools WithOnly: %v", err)
	}
	if len(subset) != 2 || subset[0].Name() != wvgenkit.ToolGetWikipediaPageFacts || subset[1].Name() != wvgenkit.ToolSearchWikipedia {
		t.Fatalf("unexpected subset: %v", subset)
	}

	if _, err := wvgenkit.NewTools(wv, wvgenkit.WithOnly("not_a_tool")); err == nil {
		t.Fatal("expected error for unknown tool name")
	}

	singles := []struct {
		want string
		fn   func(*wikivectors.Client, ...wvgenkit.Option) (ai.Tool, error)
	}{
		{wvgenkit.ToolSearchWikipedia, wvgenkit.NewSearchTool},
		{wvgenkit.ToolGetWikipediaPages, wvgenkit.NewPagesTool},
		{wvgenkit.ToolAnswerWikipediaQuestion, wvgenkit.NewAnswerTool},
		{wvgenkit.ToolCheckWikipediaClaims, wvgenkit.NewChecksTool},
		{wvgenkit.ToolGetWikipediaPageFacts, wvgenkit.NewFactsTool},
	}
	for _, tc := range singles {
		tl, err := tc.fn(wv)
		if err != nil {
			t.Fatalf("constructor for %s: %v", tc.want, err)
		}
		if tl.Name() != tc.want {
			t.Fatalf("got %q, want %q", tl.Name(), tc.want)
		}
	}
}

func TestPluginRegistersRetrieverAndToolsAndRunsGenerateLoop(t *testing.T) {
	wv, _, _ := newMockWikiVectors(t, standardWikiHandler)
	ctx := context.Background()

	plugin := &wvgenkit.Plugin{
		Client: wv,
		K:      3,
		Limit:  3,
	}
	if plugin.Name() != wvgenkit.Provider {
		t.Fatalf("plugin.Name() = %q, want %q", plugin.Name(), wvgenkit.Provider)
	}

	g := genkit.Init(ctx, genkit.WithPlugins(plugin))

	// Retriever registered and callable by RetrieverRef
	if genkit.LookupRetriever(g, wvgenkit.RetrieverName) == nil {
		t.Fatal("expected wikivectors/wikipedia retriever to be registered")
	}
	retResp, err := genkit.Retrieve(ctx, g,
		ai.WithRetriever(wvgenkit.RetrieverRef(nil)),
		ai.WithTextDocs("Ada Lovelace"),
	)
	if err != nil {
		t.Fatalf("genkit.Retrieve via plugin: %v", err)
	}
	if len(retResp.Documents) != 1 {
		t.Fatalf("len(Documents) = %d, want 1", len(retResp.Documents))
	}

	// All 5 tools registered
	for _, name := range wvgenkit.ToolNames() {
		if genkit.LookupTool(g, name) == nil {
			t.Fatalf("expected tool %q to be registered", name)
		}
	}

	// End-to-end genkit.Generate tool loop with fake model
	calls := 0
	mockModel := genkit.DefineModel(g, "test/mock-llm", &ai.ModelOptions{
		Label: "Mock LLM",
		Supports: &ai.ModelSupports{
			Multiturn:  true,
			SystemRole: true,
			Tools:      true,
		},
	}, func(ctx context.Context, req *ai.ModelRequest, _ ai.ModelStreamCallback) (*ai.ModelResponse, error) {
		calls++
		if calls == 1 {
			if len(req.Tools) != 5 {
				t.Errorf("expected 5 tool definitions, got %d", len(req.Tools))
			}
			return &ai.ModelResponse{
				Request: req,
				Message: ai.NewModelMessage(ai.NewToolRequestPart(&ai.ToolRequest{
					Name:  wvgenkit.ToolSearchWikipedia,
					Ref:   "call_1",
					Input: map[string]any{"query": "Ada Lovelace"},
				})),
				FinishReason: ai.FinishReasonStop,
			}, nil
		}
		// Second turn: verify tool response arrived in message history
		sawToolResp := false
		for _, msg := range req.Messages {
			for _, p := range msg.Content {
				if p.IsToolResponse() && p.ToolResponse.Name == wvgenkit.ToolSearchWikipedia {
					sawToolResp = true
				}
			}
		}
		if !sawToolResp {
			t.Error("expected search_wikipedia tool response in conversation history")
		}
		return &ai.ModelResponse{
			Request:      req,
			Message:      ai.NewModelTextMessage("Ada Lovelace was an English mathematician (https://en.wikipedia.org/wiki/Ada_Lovelace)."),
			FinishReason: ai.FinishReasonStop,
		}, nil
	})

	genResp, err := genkit.Generate(ctx, g,
		ai.WithModel(mockModel),
		ai.WithPrompt("Who was Ada Lovelace?"),
		ai.WithTools(wvgenkit.ToolRefs()...),
	)
	if err != nil {
		t.Fatalf("genkit.Generate: %v", err)
	}
	if calls != 2 {
		t.Fatalf("model calls = %d, want 2", calls)
	}
	if !strings.Contains(genResp.Text(), "https://en.wikipedia.org/wiki/Ada_Lovelace") {
		t.Fatalf("unexpected model response: %q", genResp.Text())
	}
}

func TestPluginSkipFlagsAndDefineHelpers(t *testing.T) {
	wv, _, _ := newMockWikiVectors(t, standardWikiHandler)
	ctx := context.Background()

	// SkipTools + Only
	g1 := genkit.Init(ctx, genkit.WithPlugins(&wvgenkit.Plugin{
		Client:    wv,
		SkipTools: true,
	}))
	if genkit.LookupRetriever(g1, wvgenkit.RetrieverName) == nil {
		t.Fatal("expected retriever registered when SkipTools is true")
	}
	if genkit.LookupTool(g1, wvgenkit.ToolSearchWikipedia) != nil {
		t.Fatal("expected tools skipped when SkipTools is true")
	}

	// SkipRetriever + Only subset
	g2 := genkit.Init(ctx, genkit.WithPlugins(&wvgenkit.Plugin{
		Client:        wv,
		SkipRetriever: true,
		Only:          []string{wvgenkit.ToolAnswerWikipediaQuestion},
	}))
	if genkit.LookupRetriever(g2, wvgenkit.RetrieverName) != nil {
		t.Fatal("expected retriever skipped when SkipRetriever is true")
	}
	if genkit.LookupTool(g2, wvgenkit.ToolAnswerWikipediaQuestion) == nil {
		t.Fatal("expected answer_wikipedia_question registered")
	}
	if genkit.LookupTool(g2, wvgenkit.ToolSearchWikipedia) != nil {
		t.Fatal("expected search_wikipedia omitted by Only")
	}

	// DefineRetriever and DefineTools on an existing Genkit instance
	g3 := genkit.Init(ctx)
	if _, err := wvgenkit.DefineRetriever(g3, wv, wvgenkit.WithK(2)); err != nil {
		t.Fatalf("DefineRetriever: %v", err)
	}
	refs, err := wvgenkit.DefineTools(g3, wv, wvgenkit.WithOnly(wvgenkit.ToolSearchWikipedia))
	if err != nil {
		t.Fatalf("DefineTools: %v", err)
	}
	if len(refs) != 1 || refs[0].Name() != wvgenkit.ToolSearchWikipedia {
		t.Fatalf("unexpected refs: %v", refs)
	}
	if genkit.LookupRetriever(g3, wvgenkit.RetrieverName) == nil {
		t.Fatal("DefineRetriever did not register retriever")
	}
	if genkit.LookupTool(g3, wvgenkit.ToolSearchWikipedia) == nil {
		t.Fatal("DefineTools did not register tool")
	}
}

func TestStandaloneToolsWithGenerateAndRetrieverRefConfig(t *testing.T) {
	wv, reqs, mu := newMockWikiVectors(t, standardWikiHandler)
	ctx := context.Background()

	// RetrieverRef carries default config when ai.WithConfig is omitted.
	g := genkit.Init(ctx, genkit.WithPlugins(&wvgenkit.Plugin{
		Client:    wv,
		K:         5,
		SkipTools: true,
	}))
	_, err := genkit.Retrieve(ctx, g,
		ai.WithRetriever(wvgenkit.RetrieverRef(&wvgenkit.RetrieverConfig{K: 2})),
		ai.WithTextDocs("Ada Lovelace"),
	)
	if err != nil {
		t.Fatalf("Retrieve with RetrieverRef config: %v", err)
	}
	mu.Lock()
	if (*reqs)[0].Body["limit"] != float64(2) {
		mu.Unlock()
		t.Fatalf("RetrieverRef K = %v, want 2", (*reqs)[0].Body["limit"])
	}
	mu.Unlock()

	// Standalone NewTools passed straight to ai.WithTools without plugin registration.
	agentTools, err := wvgenkit.NewTools(wv, wvgenkit.WithOnly(wvgenkit.ToolGetWikipediaPageFacts))
	if err != nil {
		t.Fatalf("NewTools: %v", err)
	}
	calls := 0
	mockModel := genkit.DefineModel(g, "test/mock-standalone", &ai.ModelOptions{
		Label: "Mock Standalone",
		Supports: &ai.ModelSupports{
			Multiturn:  true,
			SystemRole: true,
			Tools:      true,
		},
	}, func(ctx context.Context, req *ai.ModelRequest, _ ai.ModelStreamCallback) (*ai.ModelResponse, error) {
		calls++
		if calls == 1 {
			return &ai.ModelResponse{
				Request: req,
				Message: ai.NewModelMessage(ai.NewToolRequestPart(&ai.ToolRequest{
					Name:  wvgenkit.ToolGetWikipediaPageFacts,
					Ref:   "c1",
					Input: map[string]any{"title": "Ada Lovelace"},
				})),
				FinishReason: ai.FinishReasonStop,
			}, nil
		}
		return &ai.ModelResponse{
			Request:      req,
			Message:      ai.NewModelTextMessage("Born 10 December 1815."),
			FinishReason: ai.FinishReasonStop,
		}, nil
	})

	resp, err := genkit.Generate(ctx, g,
		ai.WithModel(mockModel),
		ai.WithPrompt("When was Ada Lovelace born?"),
		ai.WithTools(agentTools...),
	)
	if err != nil {
		t.Fatalf("Generate with standalone tools: %v", err)
	}
	if calls != 2 || !strings.Contains(resp.Text(), "1815") {
		t.Fatalf("unexpected standalone generate result: calls=%d text=%q", calls, resp.Text())
	}
}
