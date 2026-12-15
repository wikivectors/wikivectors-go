package eino_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/cloudwego/eino/callbacks"
	"github.com/cloudwego/eino/components"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/components/retriever"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/eino/flow/agent/react"
	"github.com/cloudwego/eino/schema"
	wikivectors "github.com/wikivectors/wikivectors-go"
	wveino "github.com/wikivectors/wikivectors-go/eino"
)

func newMockClient(t *testing.T, handler http.HandlerFunc) *wikivectors.Client {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	c, err := wikivectors.New("wv_test_key",
		wikivectors.WithBaseURL(srv.URL),
		wikivectors.WithHTTPClient(srv.Client()),
		wikivectors.WithMaxRetries(0),
	)
	if err != nil {
		t.Fatalf("wikivectors.New: %v", err)
	}
	return c
}

func TestToolNamesAndConstants(t *testing.T) {
	want := []string{
		wveino.ToolSearchWikipedia,
		wveino.ToolGetWikipediaPages,
		wveino.ToolAnswerWikipediaQuestion,
		wveino.ToolCheckWikipediaClaims,
		wveino.ToolGetWikipediaPageFacts,
	}
	got := wveino.ToolNames()
	if !slices.Equal(got, want) {
		t.Fatalf("ToolNames() = %v, want %v", got, want)
	}
	got[0] = "mutated"
	if wveino.ToolNames()[0] != wveino.ToolSearchWikipedia {
		t.Fatal("ToolNames() did not return a defensive copy")
	}
}

func TestRetrieverInterfaceAndRetrieve(t *testing.T) {
	var seenBody map[string]any
	client := newMockClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/search" {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if err := json.NewDecoder(r.Body).Decode(&seenBody); err != nil {
			t.Errorf("decode body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"results": [
				{
					"passage_id": 101,
					"page_id": 42,
					"title": "Ada Lovelace",
					"section": "Biography",
					"text": "Augusta Ada King, Countess of Lovelace was an English mathematician.",
					"url": "https://en.wikipedia.org/wiki/Ada_Lovelace",
					"permalink": "https://en.wikipedia.org/w/index.php?oldid=123456",
					"revision_id": 123456,
					"revised_at": "2026-12-10T12:00:00Z",
					"description": "English mathematician and writer (1815-1852)",
					"wikidata_id": "Q7259",
					"license": "CC BY-SA 4.0",
					"attribution": "Wikipedia: Ada Lovelace (CC BY-SA 4.0)",
					"score": 0.92
				},
				{
					"passage_id": 0,
					"page_id": 99,
					"title": "Analytical Engine",
					"section": "",
					"text": "The Analytical Engine was a proposed mechanical general-purpose computer.",
					"url": "https://en.wikipedia.org/wiki/Analytical_Engine",
					"permalink": "https://en.wikipedia.org/w/index.php?oldid=654321",
					"revision_id": 654321,
					"score": 0.41
				}
			],
			"mode": "hybrid",
			"request_id": "req_ret_1"
		}`))
	})

	ret, err := wveino.NewRetriever(client,
		wveino.WithTopK(4),
		wveino.WithMinMatch(0.25),
		wveino.WithMaxAgeDays(365),
	)
	if err != nil {
		t.Fatalf("NewRetriever: %v", err)
	}

	var _ retriever.Retriever = ret
	var _ components.Typer = ret
	var _ components.Checker = ret

	if typ, ok := components.GetType(ret); !ok || typ != "WikiVectors" {
		t.Fatalf("GetType = (%q, %v), want (WikiVectors, true)", typ, ok)
	}
	if !components.IsCallbacksEnabled(ret) {
		t.Fatal("IsCallbacksEnabled() = false, want true")
	}

	docs, err := ret.Retrieve(context.Background(), "who was Ada Lovelace")
	if err != nil {
		t.Fatalf("Retrieve: %v", err)
	}
	if got := seenBody["query"]; got != "who was Ada Lovelace" {
		t.Fatalf("query = %v", got)
	}
	if got := seenBody["limit"]; got != float64(4) {
		t.Fatalf("limit = %v, want 4", got)
	}
	if got := seenBody["min_match"]; got != 0.25 {
		t.Fatalf("min_match = %v, want 0.25", got)
	}
	if got := seenBody["max_age_days"]; got != float64(365) {
		t.Fatalf("max_age_days = %v, want 365", got)
	}

	if len(docs) != 2 {
		t.Fatalf("len(docs) = %d, want 2", len(docs))
	}
	d0 := docs[0]
	if d0.ID != "101" {
		t.Fatalf("d0.ID = %q, want 101", d0.ID)
	}
	if !strings.Contains(d0.Content, "English mathematician") {
		t.Fatalf("d0.Content = %q", d0.Content)
	}
	if d0.Score() != 0.92 {
		t.Fatalf("d0.Score() = %v, want 0.92", d0.Score())
	}
	if d0.MetaData["title"] != "Ada Lovelace" || d0.MetaData["section"] != "Biography" {
		t.Fatalf("d0 title/section metadata = %v", d0.MetaData)
	}
	if d0.MetaData["permalink"] != "https://en.wikipedia.org/w/index.php?oldid=123456" {
		t.Fatalf("d0 permalink = %v", d0.MetaData["permalink"])
	}
	if d0.MetaData["revision_id"] != int64(123456) {
		t.Fatalf("d0 revision_id = %v", d0.MetaData["revision_id"])
	}
	if d0.MetaData["revised_at"] != "2026-12-10T12:00:00Z" {
		t.Fatalf("d0 revised_at = %v", d0.MetaData["revised_at"])
	}
	if d0.MetaData["wikidata_id"] != "Q7259" {
		t.Fatalf("d0 wikidata_id = %v", d0.MetaData["wikidata_id"])
	}
	if d0.MetaData["license"] != "CC BY-SA 4.0" {
		t.Fatalf("d0 license = %v", d0.MetaData["license"])
	}

	// Fallback ID and license on second passage
	d1 := docs[1]
	if d1.ID != "99:654321:1" {
		t.Fatalf("d1.ID = %q, want 99:654321:1", d1.ID)
	}
	if d1.MetaData["license"] != "CC BY-SA 4.0" {
		t.Fatalf("d1 fallback license = %v, want CC BY-SA 4.0", d1.MetaData["license"])
	}

	// Call-time options: TopK override and ScoreThreshold filtering
	filtered, err := ret.Retrieve(
		context.Background(),
		"who was Ada Lovelace",
		retriever.WithTopK(2),
		retriever.WithScoreThreshold(0.5),
	)
	if err != nil {
		t.Fatalf("Retrieve with call-time opts: %v", err)
	}
	if got := seenBody["limit"]; got != float64(2) {
		t.Fatalf("override limit = %v, want 2", got)
	}
	if len(filtered) != 1 || filtered[0].MetaData["title"] != "Ada Lovelace" {
		t.Fatalf("filtered docs = %+v, want only Ada Lovelace", filtered)
	}
}

func TestRetrieverLimitClampingAndCallbacks(t *testing.T) {
	var seenLimit float64
	var failReq atomic.Bool
	client := newMockClient(t, func(w http.ResponseWriter, r *http.Request) {
		if failReq.Load() {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"code":"invalid_key","message":"bad key"}}`))
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		seenLimit, _ = body["limit"].(float64)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"results":[{"passage_id":7,"title":"Go","text":"Go is a language.","url":"https://en.wikipedia.org/wiki/Go","score":0.8}]}`))
	})

	ret, err := wveino.NewRetriever(client, wveino.WithTopK(99))
	if err != nil {
		t.Fatalf("NewRetriever: %v", err)
	}

	var startInput *retriever.CallbackInput
	var endOutput *retriever.CallbackOutput
	var gotErr error
	var gotRunInfo *callbacks.RunInfo
	handler := callbacks.NewHandlerBuilder().
		OnStartFn(func(ctx context.Context, info *callbacks.RunInfo, input callbacks.CallbackInput) context.Context {
			gotRunInfo = info
			startInput = retriever.ConvCallbackInput(input)
			return ctx
		}).
		OnEndFn(func(ctx context.Context, info *callbacks.RunInfo, output callbacks.CallbackOutput) context.Context {
			endOutput = retriever.ConvCallbackOutput(output)
			return ctx
		}).
		OnErrorFn(func(ctx context.Context, info *callbacks.RunInfo, err error) context.Context {
			gotErr = err
			return ctx
		}).
		Build()

	ctx := callbacks.InitCallbacks(context.Background(), nil, handler)
	docs, err := ret.Retrieve(ctx, "golang")
	if err != nil {
		t.Fatalf("Retrieve: %v", err)
	}
	if seenLimit != 20 {
		t.Fatalf("clamped limit = %v, want 20", seenLimit)
	}
	if gotRunInfo == nil || gotRunInfo.Type != "WikiVectors" || gotRunInfo.Component != components.ComponentOfRetriever {
		t.Fatalf("RunInfo = %+v", gotRunInfo)
	}
	if startInput == nil || startInput.Query != "golang" || startInput.TopK != 20 {
		t.Fatalf("startInput = %+v", startInput)
	}
	if endOutput == nil || len(endOutput.Docs) != len(docs) {
		t.Fatalf("endOutput = %+v", endOutput)
	}

	failReq.Store(true)
	_, err = ret.Retrieve(ctx, "golang")
	if err == nil || gotErr == nil {
		t.Fatalf("expected error + callback OnError, err=%v gotErr=%v", err, gotErr)
	}
	var wvErr *wikivectors.Error
	if !errors.As(err, &wvErr) || wvErr.Code != "invalid_key" {
		t.Fatalf("expected *wikivectors.Error invalid_key, got %v", err)
	}
}

func TestRetrieverInEinoGraph(t *testing.T) {
	client := newMockClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"results":[{"passage_id":1,"title":"Tokyo","text":"Tokyo is the capital of Japan.","url":"https://en.wikipedia.org/wiki/Tokyo","score":0.95}]}`))
	})
	ret, err := wveino.NewRetriever(client, wveino.WithTopK(3))
	if err != nil {
		t.Fatalf("NewRetriever: %v", err)
	}

	g := compose.NewGraph[string, []*schema.Document]()
	if err := g.AddRetrieverNode("wiki_retriever", ret); err != nil {
		t.Fatalf("AddRetrieverNode: %v", err)
	}
	if err := g.AddEdge(compose.START, "wiki_retriever"); err != nil {
		t.Fatalf("AddEdge START: %v", err)
	}
	if err := g.AddEdge("wiki_retriever", compose.END); err != nil {
		t.Fatalf("AddEdge END: %v", err)
	}
	runnable, err := g.Compile(context.Background())
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	docs, err := runnable.Invoke(context.Background(), "capital of Japan")
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if len(docs) != 1 || docs[0].MetaData["title"] != "Tokyo" {
		t.Fatalf("graph docs = %+v", docs)
	}
}

func TestNewToolsSchemasAndConstructors(t *testing.T) {
	client := newMockClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	baseTools, err := wveino.NewTools(client, wveino.WithLimit(3))
	if err != nil {
		t.Fatalf("NewTools: %v", err)
	}
	if len(baseTools) != 5 {
		t.Fatalf("len(baseTools) = %d, want 5", len(baseTools))
	}

	ctx := context.Background()
	wantNames := wveino.ToolNames()
	for i, bt := range baseTools {
		inv, ok := bt.(tool.InvokableTool)
		if !ok {
			t.Fatalf("tool %d does not implement tool.InvokableTool", i)
		}
		if typ, ok := components.GetType(inv); !ok || typ != "WikiVectors" {
			t.Fatalf("tool %d GetType = (%q, %v), want WikiVectors", i, typ, ok)
		}
		info, err := bt.Info(ctx)
		if err != nil {
			t.Fatalf("tool %d Info: %v", i, err)
		}
		if info.Name != wantNames[i] {
			t.Fatalf("tool %d name = %q, want %q", i, info.Name, wantNames[i])
		}
		if info.Desc == "" {
			t.Fatalf("tool %q has empty Desc", info.Name)
		}
		js, err := info.ParamsOneOf.ToJSONSchema()
		if err != nil || js == nil {
			t.Fatalf("tool %q ToJSONSchema: %v", info.Name, err)
		}
		if js.Type != "object" {
			t.Fatalf("tool %q schema.Type = %q, want object", info.Name, js.Type)
		}
		if js.Properties == nil || js.Properties.Len() == 0 {
			t.Fatalf("tool %q has no properties", info.Name)
		}
		if len(js.Required) == 0 {
			t.Fatalf("tool %q has no required fields", info.Name)
		}
		// Ensure ToolInfo marshals cleanly to JSON (used by model adapters & serialization).
		if _, err := json.Marshal(info); err != nil {
			t.Fatalf("tool %q MarshalJSON: %v", info.Name, err)
		}
		if info.Name == wveino.ToolCheckWikipediaClaims {
			checksProp, ok := js.Properties.Get("checks")
			if !ok || checksProp.Items == nil || checksProp.Items.Properties == nil {
				t.Fatalf("check_wikipedia_claims missing nested items schema: %+v", checksProp)
			}
			typeProp, ok := checksProp.Items.Properties.Get("type")
			if !ok || len(typeProp.Enum) != 4 {
				t.Fatalf("check_wikipedia_claims item type enum = %+v, want 4", typeProp)
			}
		}
	}

	// Single constructors
	singles := []struct {
		want string
		fn   func(*wikivectors.Client, ...wveino.Option) (tool.InvokableTool, error)
	}{
		{wveino.ToolSearchWikipedia, wveino.NewSearchTool},
		{wveino.ToolGetWikipediaPages, wveino.NewPagesTool},
		{wveino.ToolAnswerWikipediaQuestion, wveino.NewAnswerTool},
		{wveino.ToolCheckWikipediaClaims, wveino.NewChecksTool},
		{wveino.ToolGetWikipediaPageFacts, wveino.NewFactsTool},
	}
	for _, tc := range singles {
		st, err := tc.fn(client)
		if err != nil {
			t.Fatalf("single %s: %v", tc.want, err)
		}
		info, err := st.Info(ctx)
		if err != nil || info.Name != tc.want {
			t.Fatalf("single %s Info = (%+v, %v)", tc.want, info, err)
		}
	}

	// WithOnly ordering and unknown tool error
	subset, err := wveino.NewInvokableTools(client, wveino.WithOnly(wveino.ToolGetWikipediaPageFacts, wveino.ToolSearchWikipedia))
	if err != nil {
		t.Fatalf("NewInvokableTools WithOnly: %v", err)
	}
	if len(subset) != 2 {
		t.Fatalf("len(subset) = %d, want 2", len(subset))
	}
	i0, _ := subset[0].Info(ctx)
	i1, _ := subset[1].Info(ctx)
	if i0.Name != wveino.ToolGetWikipediaPageFacts || i1.Name != wveino.ToolSearchWikipedia {
		t.Fatalf("subset order = [%s, %s]", i0.Name, i1.Name)
	}
	if _, err := wveino.NewTools(client, wveino.WithOnly("nope")); err == nil {
		t.Fatal("expected error for unknown tool name")
	}
}

func TestAllFiveToolsInvokableRun(t *testing.T) {
	var seenSearchLimit float64
	var seenFactsAsOf string
	client := newMockClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/search":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			seenSearchLimit, _ = body["limit"].(float64)
			_, _ = w.Write([]byte(`{"results":[{"title":"Ada Lovelace","section":"Lead","text":"Mathematician.","url":"https://en.wikipedia.org/wiki/Ada_Lovelace","permalink":"https://en.wikipedia.org/w/index.php?oldid=11","revision_id":11}]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v1/pages":
			_, _ = w.Write([]byte(`{"pages":[{"query":"Ada Lovelace","found":true,"title":"Ada Lovelace","description":"English mathematician","text":"Lead text.","url":"https://en.wikipedia.org/wiki/Ada_Lovelace","permalink":"https://en.wikipedia.org/w/index.php?oldid=11","revision_id":11}]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v1/answer":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if _, isChecks := body["checks"]; isChecks {
				_, _ = w.Write([]byte(`{"answered":1,"checks":[{"name":"born","question":"When was Ada born?","type":"number","answered":true,"value":1815,"answer":"1815","sources":[]}]}`))
			} else {
				_, _ = w.Write([]byte(`{"answered":true,"answer":"1815","detail":"Born in 1815 [1].","sources":[{"ref":1,"title":"Ada Lovelace","url":"https://en.wikipedia.org/wiki/Ada_Lovelace","permalink":"https://en.wikipedia.org/w/index.php?oldid=11","revision_id":11,"text":"Born 10 December 1815."}]}`))
			}
		case r.Method == http.MethodGet && r.URL.Path == "/v1/pages/Tokyo/facts":
			seenFactsAsOf = r.URL.Query().Get("as_of")
			_, _ = w.Write([]byte(`{"found":true,"title":"Tokyo","status":"ok","url":"https://en.wikipedia.org/wiki/Tokyo","permalink":"https://en.wikipedia.org/w/index.php?oldid=22","revision_id":22,"infobox":{"type":"settlement","facts":[{"label":"Population","value":"14,094,034"}]}}`))
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	})

	invTools, err := wveino.NewInvokableTools(client, wveino.WithLimit(3))
	if err != nil {
		t.Fatalf("NewInvokableTools: %v", err)
	}
	byName := map[string]tool.InvokableTool{}
	ctx := context.Background()
	for _, it := range invTools {
		info, _ := it.Info(ctx)
		byName[info.Name] = it
	}

	out, err := byName[wveino.ToolSearchWikipedia].InvokableRun(ctx, `{"query":"Ada Lovelace"}`)
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if seenSearchLimit != 3 || !strings.Contains(out, "Ada Lovelace") || !strings.Contains(out, "CC BY-SA 4.0") {
		t.Fatalf("search limit=%v out=%s", seenSearchLimit, out)
	}

	out, err = byName[wveino.ToolGetWikipediaPages].InvokableRun(ctx, `{"titles":["Ada Lovelace"]}`)
	if err != nil || !strings.Contains(out, `"found":true`) {
		t.Fatalf("pages err=%v out=%s", err, out)
	}

	out, err = byName[wveino.ToolAnswerWikipediaQuestion].InvokableRun(ctx, `{"question":"When was Ada Lovelace born?"}`)
	if err != nil || !strings.Contains(out, `"answer":"1815"`) {
		t.Fatalf("answer err=%v out=%s", err, out)
	}

	out, err = byName[wveino.ToolCheckWikipediaClaims].InvokableRun(ctx, `{"checks":[{"name":"born","question":"When was Ada born?","type":"number"}]}`)
	if err != nil || !strings.Contains(out, `"value":1815`) {
		t.Fatalf("checks err=%v out=%s", err, out)
	}

	out, err = byName[wveino.ToolGetWikipediaPageFacts].InvokableRun(ctx, `{"title":"Tokyo","as_of":"2025-01-01"}`)
	if err != nil || seenFactsAsOf != "2025-01-01" || !strings.Contains(out, "14,094,034") {
		t.Fatalf("facts err=%v as_of=%q out=%s", err, seenFactsAsOf, out)
	}

	// Validation error cases
	if _, err := byName[wveino.ToolSearchWikipedia].InvokableRun(ctx, `{}`); err == nil {
		t.Fatal("expected error for missing query")
	}
	if _, err := byName[wveino.ToolSearchWikipedia].InvokableRun(ctx, `{"query":"ok","extra":1}`); err == nil {
		t.Fatal("expected error for unknown arg")
	}
	if _, err := byName[wveino.ToolSearchWikipedia].InvokableRun(ctx, `not-json`); err == nil {
		t.Fatal("expected error for malformed JSON")
	}
}

type mockToolCallingModel struct {
	mu    sync.Mutex
	calls int
	tools []*schema.ToolInfo
}

func (m *mockToolCallingModel) Generate(_ context.Context, input []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls++
	if m.calls == 1 {
		return &schema.Message{
			Role: schema.Assistant,
			ToolCalls: []schema.ToolCall{
				{
					ID:   "call_1",
					Type: "function",
					Function: schema.FunctionCall{
						Name:      wveino.ToolGetWikipediaPageFacts,
						Arguments: `{"title":"Tokyo"}`,
					},
				},
			},
		}, nil
	}
	var toolResp string
	for _, msg := range input {
		if msg.Role == schema.Tool {
			toolResp = msg.Content
		}
	}
	return &schema.Message{
		Role:    schema.Assistant,
		Content: "Tokyo population from Wikipedia: " + toolResp,
	}, nil
}

func (m *mockToolCallingModel) Stream(ctx context.Context, input []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	msg, err := m.Generate(ctx, input, opts...)
	if err != nil {
		return nil, err
	}
	sr, sw := schema.Pipe[*schema.Message](1)
	sw.Send(msg, nil)
	sw.Close()
	return sr, nil
}

func (m *mockToolCallingModel) WithTools(tools []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	cp := &mockToolCallingModel{tools: slices.Clone(tools)}
	return cp, nil
}

func TestToolsInToolsNodeAndReactAgent(t *testing.T) {
	client := newMockClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"found":true,"title":"Tokyo","status":"ok","url":"https://en.wikipedia.org/wiki/Tokyo","permalink":"https://en.wikipedia.org/w/index.php?oldid=22","revision_id":22,"infobox":{"type":"settlement","facts":[{"label":"Population","value":"14,094,034"}]}}`))
	})

	ctx := context.Background()
	baseTools, err := wveino.NewTools(client, wveino.WithLimit(3))
	if err != nil {
		t.Fatalf("NewTools: %v", err)
	}

	// 1. Direct compose.ToolsNode test
	tn, err := compose.NewToolNode(ctx, &compose.ToolsNodeConfig{Tools: baseTools})
	if err != nil {
		t.Fatalf("NewToolNode: %v", err)
	}
	toolMsgs, err := tn.Invoke(ctx, &schema.Message{
		Role: schema.Assistant,
		ToolCalls: []schema.ToolCall{
			{
				ID:   "tc_1",
				Type: "function",
				Function: schema.FunctionCall{
					Name:      wveino.ToolGetWikipediaPageFacts,
					Arguments: `{"title":"Tokyo"}`,
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("ToolsNode.Invoke: %v", err)
	}
	if len(toolMsgs) != 1 || !strings.Contains(toolMsgs[0].Content, "14,094,034") {
		t.Fatalf("toolMsgs = %+v", toolMsgs)
	}

	// 2. Full ReAct Agent test
	ag, err := react.NewAgent(ctx, &react.AgentConfig{
		ToolCallingModel: &mockToolCallingModel{},
		ToolsConfig: compose.ToolsNodeConfig{
			Tools: baseTools,
		},
	})
	if err != nil {
		t.Fatalf("react.NewAgent: %v", err)
	}
	ans, err := ag.Generate(ctx, []*schema.Message{
		schema.UserMessage("What is the population of Tokyo?"),
	})
	if err != nil {
		t.Fatalf("Agent.Generate: %v", err)
	}
	if !strings.Contains(ans.Content, "14,094,034") || !strings.Contains(ans.Content, "oldid=22") {
		t.Fatalf("unexpected ReAct answer: %q", ans.Content)
	}
}

func TestNilClientEnvAndConcurrency(t *testing.T) {
	t.Setenv("WIKIVECTORS_KEY", "")
	t.Setenv("WIKIVECTORS_API_KEY", "")
	if _, err := wveino.NewRetriever(nil); err == nil {
		t.Fatal("expected error when client is nil and WIKIVECTORS_KEY is empty")
	}
	if _, err := wveino.NewTools(nil); err == nil {
		t.Fatal("expected error when client is nil and WIKIVECTORS_KEY is empty")
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"results":[{"passage_id":5,"title":"Go","text":"Go is open source.","url":"https://en.wikipedia.org/wiki/Go","score":0.9}]}`))
	}))
	defer srv.Close()

	t.Setenv("WIKIVECTORS_KEY", "wv_env_key")
	ret, err := wveino.NewRetriever(nil, wveino.WithRetrieverClientOptions(
		wikivectors.WithBaseURL(srv.URL),
		wikivectors.WithHTTPClient(srv.Client()),
		wikivectors.WithMaxRetries(0),
	))
	if err != nil {
		t.Fatalf("NewRetriever(nil) with env: %v", err)
	}
	st, err := wveino.NewSearchTool(nil, wveino.WithClientOptions(
		wikivectors.WithBaseURL(srv.URL),
		wikivectors.WithHTTPClient(srv.Client()),
		wikivectors.WithMaxRetries(0),
	))
	if err != nil {
		t.Fatalf("NewSearchTool(nil) with env: %v", err)
	}

	var wg sync.WaitGroup
	ctx := context.Background()
	for i := 0; i < 8; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			if docs, err := ret.Retrieve(ctx, "Go"); err != nil || len(docs) != 1 {
				t.Errorf("concurrent Retrieve: %v %v", docs, err)
			}
		}()
		go func() {
			defer wg.Done()
			if _, err := st.Info(ctx); err != nil {
				t.Errorf("concurrent Info: %v", err)
			}
			if out, err := st.InvokableRun(ctx, `{"query":"Go"}`); err != nil || !strings.Contains(out, "Go") {
				t.Errorf("concurrent InvokableRun: %v %s", err, out)
			}
		}()
	}
	wg.Wait()
}
