package tools_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	wikivectors "github.com/wikivectors/wikivectors-go"
	"github.com/wikivectors/wikivectors-go/tools"
)

func newTestServer(t *testing.T, handler http.HandlerFunc) (*wikivectors.Client, *httptest.Server) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	c, err := wikivectors.New("wv_test_key",
		wikivectors.WithBaseURL(srv.URL),
		wikivectors.WithMaxRetries(0),
	)
	if err != nil {
		t.Fatalf("wikivectors.New: %v", err)
	}
	return c, srv
}

func TestSchemasAndOptions(t *testing.T) {
	c, _ := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	})

	tl, err := tools.New(c, tools.WithLimit(3))
	if err != nil {
		t.Fatalf("tools.New: %v", err)
	}
	if tl.Limit() != 3 {
		t.Fatalf("Limit() = %d, want 3", tl.Limit())
	}

	wantNames := []string{
		tools.ToolSearchWikipedia,
		tools.ToolGetWikipediaPages,
		tools.ToolAnswerWikipediaQuestion,
		tools.ToolCheckWikipediaClaims,
		tools.ToolGetWikipediaPageFacts,
	}
	gotNames := tl.Names()
	if len(gotNames) != len(wantNames) {
		t.Fatalf("Names() = %v, want %v", gotNames, wantNames)
	}
	for i, name := range wantNames {
		if gotNames[i] != name {
			t.Fatalf("Names()[%d] = %q, want %q", i, gotNames[i], name)
		}
	}

	// OpenAI Chat Completions shape
	chat := tl.OpenAIChat()
	if len(chat) != 5 {
		t.Fatalf("OpenAIChat len = %d, want 5", len(chat))
	}
	rawChat, err := json.Marshal(chat)
	if err != nil {
		t.Fatalf("marshal OpenAIChat: %v", err)
	}
	var chatDecoded []map[string]any
	if err := json.Unmarshal(rawChat, &chatDecoded); err != nil {
		t.Fatalf("unmarshal OpenAIChat: %v", err)
	}
	if chatDecoded[0]["type"] != "function" {
		t.Fatalf("chat[0].type = %v, want function", chatDecoded[0]["type"])
	}
	fn := chatDecoded[0]["function"].(map[string]any)
	if fn["name"] != "search_wikipedia" {
		t.Fatalf("chat[0].function.name = %v", fn["name"])
	}
	params := fn["parameters"].(map[string]any)
	props := params["properties"].(map[string]any)
	limProp := props["limit"].(map[string]any)
	if !strings.Contains(limProp["description"].(string), "default 3") {
		t.Fatalf("limit description = %q, want default 3", limProp["description"])
	}

	// Mutating returned schema must not affect future calls
	chat[0].Function.Parameters["mutated"] = true
	chat2 := tl.OpenAIChat()
	if _, leaked := chat2[0].Function.Parameters["mutated"]; leaked {
		t.Fatalf("mutating OpenAIChat parameters leaked into next call")
	}

	// OpenAI Responses API shape
	resp := tl.OpenAIResponses()
	if len(resp) != 5 || resp[0].Type != "function" || resp[0].Name != "search_wikipedia" {
		t.Fatalf("unexpected OpenAIResponses: %+v", resp)
	}

	// Anthropic Messages API shape
	anth := tl.Anthropic()
	if len(anth) != 5 {
		t.Fatalf("Anthropic len = %d, want 5", len(anth))
	}
	rawAnth, err := json.Marshal(anth[0])
	if err != nil {
		t.Fatalf("marshal Anthropic: %v", err)
	}
	var anthMap map[string]any
	if err := json.Unmarshal(rawAnth, &anthMap); err != nil {
		t.Fatalf("unmarshal Anthropic: %v", err)
	}
	if _, ok := anthMap["input_schema"]; !ok {
		t.Fatalf("Anthropic tool missing input_schema: %s", rawAnth)
	}

	// Google Gemini shape
	gem := tl.Gemini()
	if len(gem) != 1 || len(gem[0].FunctionDeclarations) != 5 {
		t.Fatalf("unexpected Gemini tools: %+v", gem)
	}
	rawGem, err := json.Marshal(gem)
	if err != nil {
		t.Fatalf("marshal Gemini: %v", err)
	}
	var gemList []map[string]any
	if err := json.Unmarshal(rawGem, &gemList); err != nil {
		t.Fatalf("unmarshal Gemini: %v", err)
	}
	decls := gemList[0]["functionDeclarations"].([]any)
	firstDecl := decls[0].(map[string]any)
	if firstDecl["name"] != "search_wikipedia" {
		t.Fatalf("Gemini decl[0].name = %v", firstDecl["name"])
	}
	if _, ok := firstDecl["parametersJsonSchema"]; !ok {
		t.Fatalf("Gemini decl[0] missing parametersJsonSchema: %s", rawGem)
	}
}

func TestLimitClampingAndOnlySubset(t *testing.T) {
	c, _ := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {})

	lo, err := tools.New(c, tools.WithLimit(-5))
	if err != nil {
		t.Fatalf("WithLimit(-5): %v", err)
	}
	if lo.Limit() != 1 {
		t.Fatalf("Limit(-5) = %d, want 1", lo.Limit())
	}

	hi, err := tools.New(c, tools.WithLimit(99))
	if err != nil {
		t.Fatalf("WithLimit(99): %v", err)
	}
	if hi.Limit() != 10 {
		t.Fatalf("Limit(99) = %d, want 10", hi.Limit())
	}

	sub, err := tools.New(c, tools.WithOnly(tools.ToolGetWikipediaPageFacts, tools.ToolSearchWikipedia))
	if err != nil {
		t.Fatalf("WithOnly: %v", err)
	}
	if got := strings.Join(sub.Names(), ","); got != "get_wikipedia_page_facts,search_wikipedia" {
		t.Fatalf("WithOnly Names = %q", got)
	}
	if len(sub.OpenAIChat()) != 2 || len(sub.Anthropic()) != 2 || len(sub.Gemini()[0].FunctionDeclarations) != 2 {
		t.Fatalf("subset schema counts mismatch")
	}

	empty, err := tools.New(c, tools.WithOnly())
	if err != nil {
		t.Fatalf("WithOnly(): %v", err)
	}
	if len(empty.Gemini()) != 0 {
		t.Fatalf("empty Gemini() len = %d, want 0", len(empty.Gemini()))
	}

	if _, err := tools.New(c, tools.WithOnly("not_a_tool")); err == nil || !strings.Contains(err.Error(), "unknown tool") {
		t.Fatalf("expected unknown tool error, got %v", err)
	}
}

func TestCallAllFiveTools(t *testing.T) {
	var seenSearchLimit float64
	var seenPagesTitles []any
	var seenFactsAsOf string
	var seenChecksLen int

	c, _ := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/search":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			seenSearchLimit, _ = body["limit"].(float64)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"results": []map[string]any{
					{
						"passage_id":  1,
						"page_id":     42,
						"title":       "Ada Lovelace",
						"section":     "Early life",
						"text":        "Born 10 December 1815.",
						"url":         "https://en.wikipedia.org/wiki/Ada_Lovelace",
						"permalink":   "https://en.wikipedia.org/w/index.php?oldid=123",
						"revision_id": 123,
						"score":       0.95,
					},
				},
			})

		case r.Method == http.MethodPost && r.URL.Path == "/v1/pages":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			seenPagesTitles, _ = body["titles"].([]any)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"pages": []map[string]any{
					{
						"query":           "JFK",
						"found":           true,
						"title":           "John F. Kennedy",
						"redirected_from": "JFK",
						"description":     "President of the United States from 1961 to 1963",
						"text":            "John Fitzgerald Kennedy was the 35th president.",
						"url":             "https://en.wikipedia.org/wiki/John_F._Kennedy",
						"permalink":       "https://en.wikipedia.org/w/index.php?oldid=456",
						"revision_id":     456,
						"revised_at":      "2026-12-10T01:02:03Z",
					},
				},
			})

		case r.Method == http.MethodPost && r.URL.Path == "/v1/answer":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if checks, ok := body["checks"].([]any); ok {
				seenChecksLen = len(checks)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"answered": 2,
					"checks": []map[string]any{
						{
							"name":     "alive",
							"question": "Is Ada Lovelace alive?",
							"type":     "yes_no",
							"answered": true,
							"value":    false,
							"answer":   "No",
							"detail":   "Ada Lovelace died in 1852 [1].",
							"sources": []map[string]any{
								{
									"ref":         1,
									"title":       "Ada Lovelace",
									"url":         "https://en.wikipedia.org/wiki/Ada_Lovelace",
									"permalink":   "https://en.wikipedia.org/w/index.php?oldid=123",
									"revision_id": 123,
									"text":        "She died on 27 November 1852.",
								},
							},
						},
						{
							"name":             "unknown",
							"question":         "What was her favorite tea?",
							"type":             "text",
							"answered":         false,
							"value":            nil,
							"no_answer_reason": "Wikipedia does not say.",
							"sources":          []map[string]any{},
						},
					},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"answered": true,
				"answer":   "10 December 1815",
				"detail":   "Ada Lovelace was born on 10 December 1815 [1].",
				"sources": []map[string]any{
					{
						"ref":         1,
						"title":       "Ada Lovelace",
						"section":     "",
						"url":         "https://en.wikipedia.org/wiki/Ada_Lovelace",
						"permalink":   "https://en.wikipedia.org/w/index.php?oldid=123",
						"revision_id": 123,
						"text":        "Augusta Ada King was born 10 December 1815.",
					},
				},
			})

		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/facts"):
			seenFactsAsOf = r.URL.Query().Get("as_of")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"found":       true,
				"title":       "Ada Lovelace",
				"description": "English mathematician and writer",
				"status":      "ok",
				"url":         "https://en.wikipedia.org/wiki/Ada_Lovelace",
				"permalink":   "https://en.wikipedia.org/w/index.php?oldid=123",
				"revision_id": 123,
				"infobox": map[string]any{
					"type": "person",
					"name": "Ada Lovelace",
					"facts": []map[string]any{
						{"label": "Born", "value": "10 December 1815", "date": "1815-12-10"},
					},
				},
			})

		default:
			http.NotFound(w, r)
		}
	})

	tl, err := tools.New(c, tools.WithLimit(4))
	if err != nil {
		t.Fatalf("tools.New: %v", err)
	}
	ctx := context.Background()

	// 1. search_wikipedia via JSON string arguments (like OpenAI tool_calls)
	sJSON, err := tl.CallJSON(ctx, tools.ToolSearchWikipedia, `{"query":"Ada Lovelace born"}`)
	if err != nil {
		t.Fatalf("CallJSON search_wikipedia: %v", err)
	}
	if seenSearchLimit != 4 {
		t.Fatalf("search limit = %v, want 4", seenSearchLimit)
	}
	var sOut map[string]any
	if err := json.Unmarshal([]byte(sJSON), &sOut); err != nil {
		t.Fatalf("unmarshal search output: %v", err)
	}
	if sOut["license"] != "Wikipedia text, CC BY-SA 4.0: cite the url." {
		t.Fatalf("missing license: %v", sOut["license"])
	}
	results := sOut["results"].([]any)
	first := results[0].(map[string]any)
	if first["title"] != "Ada Lovelace" || first["permalink"] != "https://en.wikipedia.org/w/index.php?oldid=123" {
		t.Fatalf("unexpected search result: %v", first)
	}
	if _, hasScore := first["score"]; hasScore {
		t.Fatalf("search tool output should stay compact and omit score: %v", first)
	}

	// Explicit limit > 10 is clamped to 10
	if _, err := tl.Call(ctx, tools.ToolSearchWikipedia, map[string]any{"query": "Ada", "limit": 50}); err != nil {
		t.Fatalf("Call search_wikipedia high limit: %v", err)
	}
	if seenSearchLimit != 10 {
		t.Fatalf("clamped search limit = %v, want 10", seenSearchLimit)
	}

	// 2. get_wikipedia_pages (single string coerced to list)
	pOut, err := tl.Call(ctx, tools.ToolGetWikipediaPages, map[string]any{"titles": "JFK"})
	if err != nil {
		t.Fatalf("Call get_wikipedia_pages: %v", err)
	}
	if len(seenPagesTitles) != 1 || seenPagesTitles[0] != "JFK" {
		t.Fatalf("seenPagesTitles = %v", seenPagesTitles)
	}
	pages := pOut["pages"].([]map[string]any)
	if pages[0]["redirected_from"] != "JFK" || pages[0]["revised_at"] != "2026-12-10T01:02:03Z" {
		t.Fatalf("unexpected page result: %v", pages[0])
	}

	// 3. answer_wikipedia_question
	aOut, err := tl.Call(ctx, tools.ToolAnswerWikipediaQuestion, map[string]any{"question": "When was Ada Lovelace born?"})
	if err != nil {
		t.Fatalf("Call answer_wikipedia_question: %v", err)
	}
	if aOut["answered"] != true || aOut["answer"] != "10 December 1815" || aOut["detail"] == "" {
		t.Fatalf("unexpected answer result: %v", aOut)
	}

	// 4. check_wikipedia_claims
	cOut, err := tl.Call(ctx, tools.ToolCheckWikipediaClaims, map[string]any{
		"checks": []map[string]any{
			{"name": "alive", "question": "Is Ada Lovelace alive?", "type": "yes_no"},
			{"name": "unknown", "question": "What was her favorite tea?"},
		},
		"type": "text",
	})
	if err != nil {
		t.Fatalf("Call check_wikipedia_claims: %v", err)
	}
	if seenChecksLen != 2 || cOut["answered"] != 2 {
		t.Fatalf("unexpected checks result: seen=%d out=%v", seenChecksLen, cOut)
	}
	checksOut := cOut["checks"].([]map[string]any)
	if checksOut[0]["value"] != false {
		t.Fatalf("expected boolean false value preserved, got %#v", checksOut[0]["value"])
	}
	if _, hasVal := checksOut[1]["value"]; !hasVal || checksOut[1]["value"] != nil {
		t.Fatalf("expected nil value key present, got %#v", checksOut[1])
	}

	// 5. get_wikipedia_page_facts with as_of
	fOut, err := tl.Call(ctx, tools.ToolGetWikipediaPageFacts, map[string]any{"title": "Ada Lovelace", "as_of": "2020-06-01"})
	if err != nil {
		t.Fatalf("Call get_wikipedia_page_facts: %v", err)
	}
	if seenFactsAsOf != "2020-06-01" {
		t.Fatalf("seenFactsAsOf = %q, want 2020-06-01", seenFactsAsOf)
	}
	ib := fOut["infobox"].(map[string]any)
	if ib["type"] != "person" {
		t.Fatalf("unexpected infobox: %v", ib)
	}
}

func TestCallValidationAndAPIErrors(t *testing.T) {
	c, _ := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"error": map[string]any{
				"code":    "invalid_api_key",
				"message": "bad key",
			},
		})
	})

	tl, err := tools.New(c, tools.WithOnly(tools.ToolSearchWikipedia))
	if err != nil {
		t.Fatalf("tools.New: %v", err)
	}
	ctx := context.Background()

	cases := []struct {
		name    string
		tool    string
		args    any
		wantErr string
	}{
		{"unknown tool", "bogus", nil, "unknown tool"},
		{"disabled tool", tools.ToolGetWikipediaPageFacts, map[string]any{"title": "Tokyo"}, "not enabled"},
		{"invalid json", tools.ToolSearchWikipedia, "{bad", "invalid JSON"},
		{"non-object json", tools.ToolSearchWikipedia, `[1,2]`, "JSON object"},
		{"unknown arg", tools.ToolSearchWikipedia, map[string]any{"query": "hi", "extra": 1}, "unknown argument"},
		{"missing required", tools.ToolSearchWikipedia, map[string]any{}, "missing required"},
		{"wrong query type", tools.ToolSearchWikipedia, map[string]any{"query": 123}, "must be a string"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := tl.Call(ctx, tc.tool, tc.args)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("Call(%q, %v) err = %v, want substring %q", tc.tool, tc.args, err, tc.wantErr)
			}
		})
	}

	// API errors propagate as *wikivectors.Error
	_, err = tl.Call(ctx, tools.ToolSearchWikipedia, map[string]any{"query": "Ada Lovelace"})
	var wvErr *wikivectors.Error
	if !errors.As(err, &wvErr) || wvErr.Code != "invalid_api_key" {
		t.Fatalf("expected *wikivectors.Error invalid_api_key, got %v", err)
	}
}

func TestNewNilClientReadsEnv(t *testing.T) {
	t.Setenv("WIKIVECTORS_KEY", "")
	t.Setenv("WIKIVECTORS_API_KEY", "")
	if _, err := tools.New(nil); err == nil {
		t.Fatalf("expected error when WIKIVECTORS_KEY is empty")
	}

	t.Setenv("WIKIVECTORS_KEY", "wv_test_from_env")
	tl, err := tools.New(nil)
	if err != nil {
		t.Fatalf("tools.New(nil) with env key: %v", err)
	}
	if len(tl.Names()) != 5 {
		t.Fatalf("expected 5 tools, got %d", len(tl.Names()))
	}
}
