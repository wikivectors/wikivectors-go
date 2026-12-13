// Package tools provides zero-dependency Wikipedia agent tool schemas and a
// tool-call runner for OpenAI (Chat Completions and Responses API), Anthropic
// Messages API, and Google Gemini (google.golang.org/genai and REST API).
//
// Pass the generated tool definitions to your LLM client, then feed the model's
// tool call name and arguments straight into Tools.Call or Tools.CallJSON.
//
// Wikipedia text returned by the tools is licensed under CC BY-SA 4.0: cite the
// URL or permalink returned with each result.
package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	wikivectors "github.com/wikivectors/wikivectors-go"
)

const (
	licenseNote = "Wikipedia text, CC BY-SA 4.0: cite the url."
	maxLimit    = 10

	// ToolSearchWikipedia searches current English Wikipedia paragraphs by meaning.
	ToolSearchWikipedia = "search_wikipedia"
	// ToolGetWikipediaPages looks up Wikipedia pages by exact title.
	ToolGetWikipediaPages = "get_wikipedia_pages"
	// ToolAnswerWikipediaQuestion returns a short cited answer from Wikipedia.
	ToolAnswerWikipediaQuestion = "answer_wikipedia_question"
	// ToolCheckWikipediaClaims checks 1 to 10 typed claims in parallel.
	ToolCheckWikipediaClaims = "check_wikipedia_claims"
	// ToolGetWikipediaPageFacts reads structured infobox facts for a Wikipedia page.
	ToolGetWikipediaPageFacts = "get_wikipedia_page_facts"
)

var allToolNames = []string{
	ToolSearchWikipedia,
	ToolGetWikipediaPages,
	ToolAnswerWikipediaQuestion,
	ToolCheckWikipediaClaims,
	ToolGetWikipediaPageFacts,
}

// ToolNames returns all five supported agent tool names in canonical order.
func ToolNames() []string {
	out := make([]string, len(allToolNames))
	copy(out, allToolNames)
	return out
}

// OpenAIChatFunction is the function definition inside an OpenAIChatTool.
type OpenAIChatFunction struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}

// OpenAIChatTool is one tool entry for OpenAI Chat Completions
// (and OpenAI-compatible APIs like OpenRouter, Groq, Ollama, and LM Studio).
type OpenAIChatTool struct {
	Type     string             `json:"type"`
	Function OpenAIChatFunction `json:"function"`
}

// OpenAIResponsesTool is one tool entry for the OpenAI Responses API.
type OpenAIResponsesTool struct {
	Type        string         `json:"type"`
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}

// AnthropicTool is one tool entry for the Anthropic Messages API.
type AnthropicTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"input_schema"`
}

// GeminiFunctionDeclaration is one function declaration inside a GeminiTool.
type GeminiFunctionDeclaration struct {
	Name                 string         `json:"name"`
	Description          string         `json:"description"`
	ParametersJsonSchema map[string]any `json:"parametersJsonSchema"`
}

// GeminiTool is a tool wrapper for Google Gemini (google.golang.org/genai and REST API).
type GeminiTool struct {
	FunctionDeclarations []GeminiFunctionDeclaration `json:"functionDeclarations"`
}

type toolSpec struct {
	name        string
	description string
	parameters  map[string]any
	allowed     map[string]bool
	required    []string
}

// Option customizes a Tools instance created by New.
type Option func(*config)

type config struct {
	limit      int
	hasLimit   bool
	only       []string
	hasOnly    bool
	clientOpts []wikivectors.Option
}

// WithLimit sets the default number of paragraphs returned by search_wikipedia
// (clamped to 1..10, default 5).
func WithLimit(n int) Option {
	return func(cfg *config) {
		cfg.limit = n
		cfg.hasLimit = true
	}
}

// WithOnly restricts the enabled tools to the listed tool names, in the given order.
func WithOnly(names ...string) Option {
	return func(cfg *config) {
		cfg.only = append([]string(nil), names...)
		cfg.hasOnly = true
	}
}

// WithClientOptions passes options to wikivectors.New when New is called with a nil client.
func WithClientOptions(opts ...wikivectors.Option) Option {
	return func(cfg *config) {
		cfg.clientOpts = append(cfg.clientOpts, opts...)
	}
}

// Tools generates LLM tool schemas and executes tool calls against WikiVectors.
// A Tools instance is safe for concurrent use by multiple goroutines.
type Tools struct {
	wv    *wikivectors.Client
	limit int
	names []string
	specs map[string]toolSpec
}

// New creates a Tools instance backed by client. If client is nil, New creates
// one using wikivectors.New("") (which reads WIKIVECTORS_KEY from the environment).
func New(client *wikivectors.Client, opts ...Option) (*Tools, error) {
	var cfg config
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	if client == nil {
		var err error
		client, err = wikivectors.New("", cfg.clientOpts...)
		if err != nil {
			return nil, err
		}
	}

	limit := 5
	if cfg.hasLimit {
		limit = cfg.limit
	}
	if limit < 1 {
		limit = 1
	} else if limit > maxLimit {
		limit = maxLimit
	}

	specs := buildSpecs(limit)
	var names []string
	if !cfg.hasOnly {
		names = ToolNames()
	} else {
		names = make([]string, 0, len(cfg.only))
		for _, name := range cfg.only {
			if _, ok := specs[name]; !ok {
				return nil, fmt.Errorf("tools: unknown tool %q; use %s", name, strings.Join(allToolNames, ", "))
			}
			names = append(names, name)
		}
	}

	return &Tools{
		wv:    client,
		limit: limit,
		names: names,
		specs: specs,
	}, nil
}

// Names returns the enabled tool names, in order.
func (t *Tools) Names() []string {
	out := make([]string, len(t.names))
	copy(out, t.names)
	return out
}

// Limit returns the default paragraph limit used by search_wikipedia.
func (t *Tools) Limit() int {
	return t.limit
}

// OpenAIChat returns tool schemas for OpenAI Chat Completions
// (and OpenRouter, Groq, Ollama, and LM Studio).
func (t *Tools) OpenAIChat() []OpenAIChatTool {
	out := make([]OpenAIChatTool, 0, len(t.names))
	for _, name := range t.names {
		s := t.specs[name]
		out = append(out, OpenAIChatTool{
			Type: "function",
			Function: OpenAIChatFunction{
				Name:        s.name,
				Description: s.description,
				Parameters:  cloneMap(s.parameters),
			},
		})
	}
	return out
}

// OpenAIResponses returns tool schemas for the OpenAI Responses API.
func (t *Tools) OpenAIResponses() []OpenAIResponsesTool {
	out := make([]OpenAIResponsesTool, 0, len(t.names))
	for _, name := range t.names {
		s := t.specs[name]
		out = append(out, OpenAIResponsesTool{
			Type:        "function",
			Name:        s.name,
			Description: s.description,
			Parameters:  cloneMap(s.parameters),
		})
	}
	return out
}

// Anthropic returns tool schemas for the Anthropic Messages API.
func (t *Tools) Anthropic() []AnthropicTool {
	out := make([]AnthropicTool, 0, len(t.names))
	for _, name := range t.names {
		s := t.specs[name]
		out = append(out, AnthropicTool{
			Name:        s.name,
			Description: s.description,
			InputSchema: cloneMap(s.parameters),
		})
	}
	return out
}

// Gemini returns tool schemas for Google Gemini (google.golang.org/genai and the Gemini REST API).
func (t *Tools) Gemini() []GeminiTool {
	if len(t.names) == 0 {
		return []GeminiTool{}
	}
	decls := make([]GeminiFunctionDeclaration, 0, len(t.names))
	for _, name := range t.names {
		s := t.specs[name]
		decls = append(decls, GeminiFunctionDeclaration{
			Name:                 s.name,
			Description:          s.description,
			ParametersJsonSchema: cloneMap(s.parameters),
		})
	}
	return []GeminiTool{{FunctionDeclarations: decls}}
}

// Call executes one tool call by name and returns a compact, citation-preserving
// JSON-serializable map. args may be nil, a JSON string, []byte, json.RawMessage,
// map[string]any, or any JSON-marshalable struct.
func (t *Tools) Call(ctx context.Context, name string, args any) (map[string]any, error) {
	spec, known := t.specs[name]
	if !known {
		return nil, fmt.Errorf("tools: unknown tool %q; use %s", name, strings.Join(t.names, ", "))
	}
	if !t.isEnabled(name) {
		return nil, fmt.Errorf("tools: tool %q is not enabled; enabled: %s", name, strings.Join(t.names, ", "))
	}

	parsed, err := parseArgs(name, args)
	if err != nil {
		return nil, err
	}

	var extra []string
	for k := range parsed {
		if !spec.allowed[k] {
			extra = append(extra, k)
		}
	}
	if len(extra) > 0 {
		sort.Strings(extra)
		allowed := make([]string, 0, len(spec.allowed))
		for k := range spec.allowed {
			allowed = append(allowed, k)
		}
		sort.Strings(allowed)
		return nil, fmt.Errorf("%s: unknown argument(s) %s; allowed: %s", name, strings.Join(extra, ", "), strings.Join(allowed, ", "))
	}

	var missing []string
	for _, req := range spec.required {
		if v, ok := parsed[req]; !ok || v == nil {
			missing = append(missing, req)
		}
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("%s: missing required argument(s): %s", name, strings.Join(missing, ", "))
	}

	switch name {
	case ToolSearchWikipedia:
		return t.callSearch(ctx, parsed)
	case ToolGetWikipediaPages:
		return t.callPages(ctx, parsed)
	case ToolAnswerWikipediaQuestion:
		return t.callAnswer(ctx, parsed)
	case ToolCheckWikipediaClaims:
		return t.callChecks(ctx, parsed)
	case ToolGetWikipediaPageFacts:
		return t.callFacts(ctx, parsed)
	default:
		return nil, fmt.Errorf("tools: unknown tool %q", name)
	}
}

// CallJSON executes one tool call by name and returns a JSON string ready for
// an OpenAI tool message or Anthropic tool_result content block.
func (t *Tools) CallJSON(ctx context.Context, name string, args any) (string, error) {
	res, err := t.Call(ctx, name, args)
	if err != nil {
		return "", err
	}
	b, err := json.Marshal(res)
	if err != nil {
		return "", fmt.Errorf("%s: encode tool result: %w", name, err)
	}
	return string(b), nil
}

func (t *Tools) isEnabled(name string) bool {
	for _, n := range t.names {
		if n == name {
			return true
		}
	}
	return false
}

func (t *Tools) callSearch(ctx context.Context, args map[string]any) (map[string]any, error) {
	query, ok := args["query"].(string)
	if !ok {
		return nil, fmt.Errorf("%s: query must be a string", ToolSearchWikipedia)
	}
	k := t.limit
	if rawLimit, exists := args["limit"]; exists && rawLimit != nil {
		n, ok := toInt(rawLimit)
		if !ok {
			return nil, fmt.Errorf("%s: limit must be an integer", ToolSearchWikipedia)
		}
		if n < 1 {
			n = 1
		} else if n > maxLimit {
			n = maxLimit
		}
		k = n
	}
	resp, err := t.wv.Search(ctx, query, &wikivectors.SearchOptions{Limit: k})
	if err != nil {
		return nil, err
	}
	results := make([]map[string]any, 0, len(resp.Results))
	for _, p := range resp.Results {
		item := map[string]any{}
		setNonEmpty(item, "title", p.Title)
		setNonEmpty(item, "section", p.Section)
		setNonEmpty(item, "text", p.Text)
		setNonEmpty(item, "url", p.URL)
		setNonEmpty(item, "permalink", p.Permalink)
		if p.RevisionID != 0 {
			item["revision_id"] = p.RevisionID
		}
		results = append(results, item)
	}
	return map[string]any{
		"results": results,
		"license": licenseNote,
	}, nil
}

func (t *Tools) callPages(ctx context.Context, args map[string]any) (map[string]any, error) {
	var titles []string
	switch v := args["titles"].(type) {
	case string:
		titles = []string{v}
	case []any:
		titles = make([]string, 0, len(v))
		for _, elem := range v {
			s, ok := elem.(string)
			if !ok {
				return nil, fmt.Errorf("%s: titles must be an array of strings", ToolGetWikipediaPages)
			}
			titles = append(titles, s)
		}
	default:
		return nil, fmt.Errorf("%s: titles must be an array of strings", ToolGetWikipediaPages)
	}
	if len(titles) > 20 {
		titles = titles[:20]
	}
	resp, err := t.wv.Pages(ctx, wikivectors.PagesRequest{Titles: titles})
	if err != nil {
		return nil, err
	}
	pages := make([]map[string]any, 0, len(resp.Pages))
	for _, p := range resp.Pages {
		item := map[string]any{
			"found": p.Found,
		}
		setNonEmpty(item, "query", p.Query)
		setNonEmpty(item, "title", p.Title)
		setNonEmpty(item, "redirected_from", p.RedirectedFrom)
		setNonEmpty(item, "description", p.Description)
		setNonEmpty(item, "text", p.Text)
		setNonEmpty(item, "url", p.URL)
		setNonEmpty(item, "permalink", p.Permalink)
		if p.RevisionID != 0 {
			item["revision_id"] = p.RevisionID
		}
		if p.RevisedAt != nil {
			item["revised_at"] = p.RevisedAt.UTC().Format(time.RFC3339)
		}
		setNonEmpty(item, "reason", p.Reason)
		pages = append(pages, item)
	}
	return map[string]any{
		"pages":   pages,
		"license": licenseNote,
	}, nil
}

func (t *Tools) callAnswer(ctx context.Context, args map[string]any) (map[string]any, error) {
	question, ok := args["question"].(string)
	if !ok {
		return nil, fmt.Errorf("%s: question must be a string", ToolAnswerWikipediaQuestion)
	}
	resp, err := t.wv.Answer(ctx, question, nil)
	if err != nil {
		return nil, err
	}
	sources := make([]map[string]any, 0, len(resp.Sources))
	for _, s := range resp.Sources {
		item := map[string]any{}
		setNonEmpty(item, "title", s.Title)
		setNonEmpty(item, "section", s.Section)
		setNonEmpty(item, "url", s.URL)
		setNonEmpty(item, "permalink", s.Permalink)
		if s.RevisionID != 0 {
			item["revision_id"] = s.RevisionID
		}
		setNonEmpty(item, "text", s.Text)
		sources = append(sources, item)
	}
	var ansVal any
	if resp.Answer != nil {
		ansVal = *resp.Answer
	}
	out := map[string]any{
		"answered": resp.Answered,
		"answer":   ansVal,
		"sources":  sources,
		"license":  licenseNote,
	}
	if resp.Detail != nil && *resp.Detail != "" {
		out["detail"] = *resp.Detail
	}
	return out, nil
}

func (t *Tools) callChecks(ctx context.Context, args map[string]any) (map[string]any, error) {
	rawList, ok := args["checks"].([]any)
	if !ok {
		return nil, fmt.Errorf("%s: checks must be an array", ToolCheckWikipediaClaims)
	}
	if len(rawList) > 10 {
		rawList = rawList[:10]
	}
	rawBytes, err := json.Marshal(rawList)
	if err != nil {
		return nil, fmt.Errorf("%s: encode checks: %w", ToolCheckWikipediaClaims, err)
	}
	var checks []wikivectors.Check
	if err := json.Unmarshal(rawBytes, &checks); err != nil {
		return nil, fmt.Errorf("%s: invalid checks: %w", ToolCheckWikipediaClaims, err)
	}
	var opts *wikivectors.ChecksOptions
	if rawType, exists := args["type"]; exists && rawType != nil {
		typ, ok := rawType.(string)
		if !ok {
			return nil, fmt.Errorf("%s: type must be a string", ToolCheckWikipediaClaims)
		}
		if typ != "" {
			opts = &wikivectors.ChecksOptions{DefaultType: wikivectors.CheckType(typ)}
		}
	}
	resp, err := t.wv.Checks(ctx, checks, opts)
	if err != nil {
		return nil, err
	}
	outChecks := make([]map[string]any, 0, len(resp.Checks))
	for _, c := range resp.Checks {
		sources := make([]map[string]any, 0, len(c.Sources))
		for _, s := range c.Sources {
			src := map[string]any{}
			if s.Ref != 0 {
				src["ref"] = s.Ref
			}
			setNonEmpty(src, "title", s.Title)
			setNonEmpty(src, "section", s.Section)
			setNonEmpty(src, "url", s.URL)
			setNonEmpty(src, "permalink", s.Permalink)
			if s.RevisionID != 0 {
				src["revision_id"] = s.RevisionID
			}
			setNonEmpty(src, "text", s.Text)
			sources = append(sources, src)
		}
		item := map[string]any{
			"answered": c.Answered,
			"value":    c.Value,
			"sources":  sources,
		}
		setNonEmpty(item, "name", c.Name)
		setNonEmpty(item, "question", c.Question)
		setNonEmpty(item, "type", string(c.Type))
		if c.Answer != nil && *c.Answer != "" {
			item["answer"] = *c.Answer
		}
		if c.Detail != nil && *c.Detail != "" {
			item["detail"] = *c.Detail
		}
		if c.NoAnswerReason != nil && *c.NoAnswerReason != "" {
			item["no_answer_reason"] = *c.NoAnswerReason
		}
		outChecks = append(outChecks, item)
	}
	return map[string]any{
		"answered": resp.Answered,
		"checks":   outChecks,
		"license":  licenseNote,
	}, nil
}

func (t *Tools) callFacts(ctx context.Context, args map[string]any) (map[string]any, error) {
	title, ok := args["title"].(string)
	if !ok {
		return nil, fmt.Errorf("%s: title must be a string", ToolGetWikipediaPageFacts)
	}
	var opts *wikivectors.FactsOptions
	if rawAsOf, exists := args["as_of"]; exists && rawAsOf != nil {
		asOf, ok := rawAsOf.(string)
		if !ok {
			return nil, fmt.Errorf("%s: as_of must be a string", ToolGetWikipediaPageFacts)
		}
		if asOf != "" {
			opts = &wikivectors.FactsOptions{AsOf: asOf}
		}
	}
	resp, err := t.wv.Facts(ctx, title, opts)
	if err != nil {
		return nil, err
	}
	out := map[string]any{
		"found":   resp.Found,
		"license": licenseNote,
	}
	setNonEmpty(out, "title", resp.Title)
	setNonEmpty(out, "redirected_from", resp.RedirectedFrom)
	setNonEmpty(out, "description", resp.Description)
	setNonEmpty(out, "status", resp.Status)
	setNonEmpty(out, "url", resp.URL)
	setNonEmpty(out, "permalink", resp.Permalink)
	if resp.RevisionID != 0 {
		out["revision_id"] = resp.RevisionID
	}
	if resp.RevisedAt != nil {
		out["revised_at"] = resp.RevisedAt.UTC().Format(time.RFC3339)
	}
	setNonEmpty(out, "reason", resp.Reason)
	if resp.Infobox != nil {
		facts := make([]map[string]any, 0, len(resp.Infobox.Facts))
		for _, f := range resp.Infobox.Facts {
			fact := map[string]any{}
			setNonEmpty(fact, "section", f.Section)
			setNonEmpty(fact, "label", f.Label)
			setNonEmpty(fact, "value", f.Value)
			setNonEmpty(fact, "date", f.Date)
			facts = append(facts, fact)
		}
		ib := map[string]any{
			"facts": facts,
		}
		setNonEmpty(ib, "type", resp.Infobox.Type)
		setNonEmpty(ib, "name", resp.Infobox.Name)
		out["infobox"] = ib
	}
	return out, nil
}

func buildSpecs(defaultLimit int) map[string]toolSpec {
	searchParams := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"query": map[string]any{
				"type":        "string",
				"description": "What to look for, as a question or a few words.",
			},
			"limit": map[string]any{
				"type":        "integer",
				"minimum":     1,
				"maximum":     maxLimit,
				"description": fmt.Sprintf("Paragraphs to return (1 to %d, default %d).", maxLimit, defaultLimit),
			},
		},
		"required":             []string{"query"},
		"additionalProperties": false,
	}

	pagesParams := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"titles": map[string]any{
				"type":        "array",
				"items":       map[string]any{"type": "string"},
				"minItems":    1,
				"maxItems":    20,
				"description": `Page titles, e.g. ["Ada Lovelace"].`,
			},
		},
		"required":             []string{"titles"},
		"additionalProperties": false,
	}

	answerParams := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"question": map[string]any{
				"type":        "string",
				"description": "The factual question, in plain English.",
			},
		},
		"required":             []string{"question"},
		"additionalProperties": false,
	}

	checksParams := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"checks": map[string]any{
				"type":        "array",
				"minItems":    1,
				"maxItems":    10,
				"description": "1 to 10 questions or claims to check in parallel.",
				"items": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"name": map[string]any{
							"type":        "string",
							"description": `Optional label echoed back (e.g. "born").`,
						},
						"question": map[string]any{
							"type":        "string",
							"description": "The question or claim to check.",
						},
						"type": map[string]any{
							"type":        "string",
							"enum":        []string{"yes_no", "choice", "number", "text"},
							"description": "Answer type: yes_no, choice, number, or text.",
						},
						"options": map[string]any{
							"type":        "array",
							"items":       map[string]any{"type": "string"},
							"minItems":    2,
							"maxItems":    10,
							"description": `Choices when type is "choice" (2 to 10 items).`,
						},
					},
					"required":             []string{"question"},
					"additionalProperties": false,
				},
			},
			"type": map[string]any{
				"type":        "string",
				"enum":        []string{"yes_no", "choice", "number", "text"},
				"description": "Default type for checks that omit one.",
			},
		},
		"required":             []string{"checks"},
		"additionalProperties": false,
	}

	factsParams := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"title": map[string]any{
				"type":        "string",
				"description": `Exact Wikipedia page title, e.g. "Ada Lovelace".`,
			},
			"as_of": map[string]any{
				"type":        "string",
				"description": "Optional date (YYYY-MM-DD) for a past revision's infobox.",
			},
		},
		"required":             []string{"title"},
		"additionalProperties": false,
	}

	return map[string]toolSpec{
		ToolSearchWikipedia: {
			name: ToolSearchWikipedia,
			description: "Search current English Wikipedia in plain English. Returns the best-matching paragraphs, " +
				"each with its page title, section, link and revision. Use it for facts, people, places, " +
				"events and anything that may have changed recently. Cite the url of each paragraph you use.",
			parameters: searchParams,
			allowed:    map[string]bool{"query": true, "limit": true},
			required:   []string{"query"},
		},
		ToolGetWikipediaPages: {
			name: ToolGetWikipediaPages,
			description: "Look up English Wikipedia pages by exact title (redirects are followed). Returns each " +
				"page's short description and opening text with its link and revision, or found: false.",
			parameters: pagesParams,
			allowed:    map[string]bool{"titles": true},
			required:   []string{"titles"},
		},
		ToolAnswerWikipediaQuestion: {
			name: ToolAnswerWikipediaQuestion,
			description: "Get a short answer to a factual question from current English Wikipedia, with the " +
				"paragraphs it cites. Says answered: false rather than guess.",
			parameters: answerParams,
			allowed:    map[string]bool{"question": true},
			required:   []string{"question"},
		},
		ToolCheckWikipediaClaims: {
			name: ToolCheckWikipediaClaims,
			description: "Fact-check or answer up to 10 typed questions in parallel from current English Wikipedia " +
				"(yes_no, choice, number or text). Each check returns a typed value and cited passages, " +
				"or answered: false.",
			parameters: checksParams,
			allowed:    map[string]bool{"checks": true, "type": true},
			required:   []string{"checks"},
		},
		ToolGetWikipediaPageFacts: {
			name: ToolGetWikipediaPageFacts,
			description: "Read a Wikipedia page's infobox as structured facts (born, died, population, founders, etc.). " +
				"Pass as_of (YYYY-MM-DD) for the infobox as Wikipedia had it on that date.",
			parameters: factsParams,
			allowed:    map[string]bool{"title": true, "as_of": true},
			required:   []string{"title"},
		},
	}
}

func parseArgs(name string, args any) (map[string]any, error) {
	if args == nil {
		return map[string]any{}, nil
	}
	var raw []byte
	switch v := args.(type) {
	case string:
		trimmed := strings.TrimSpace(v)
		if trimmed == "" {
			return map[string]any{}, nil
		}
		raw = []byte(trimmed)
	case []byte:
		trimmed := strings.TrimSpace(string(v))
		if trimmed == "" {
			return map[string]any{}, nil
		}
		raw = []byte(trimmed)
	case json.RawMessage:
		trimmed := strings.TrimSpace(string(v))
		if trimmed == "" {
			return map[string]any{}, nil
		}
		raw = []byte(trimmed)
	default:
		var err error
		raw, err = json.Marshal(args)
		if err != nil {
			return nil, fmt.Errorf("%s: arguments must be a JSON object or JSON string: %w", name, err)
		}
	}
	var decoded any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return nil, fmt.Errorf("%s: invalid JSON arguments: %w", name, err)
	}
	if decoded == nil {
		return map[string]any{}, nil
	}
	obj, ok := decoded.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%s: arguments must be a JSON object", name)
	}
	return obj, nil
}

func toInt(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case int64:
		return int(n), true
	case float64:
		if math.IsNaN(n) || math.IsInf(n, 0) {
			return 0, false
		}
		return int(n), true
	case json.Number:
		if i, err := n.Int64(); err == nil {
			return int(i), true
		}
		if f, err := n.Float64(); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
			return int(f), true
		}
		return 0, false
	default:
		return 0, false
	}
}

func setNonEmpty(m map[string]any, k, v string) {
	if v != "" {
		m[k] = v
	}
}

func cloneMap(src map[string]any) map[string]any {
	out := make(map[string]any, len(src))
	for k, v := range src {
		out[k] = cloneValue(v)
	}
	return out
}

func cloneValue(v any) any {
	switch x := v.(type) {
	case map[string]any:
		return cloneMap(x)
	case []string:
		cp := make([]string, len(x))
		copy(cp, x)
		return cp
	case []any:
		cp := make([]any, len(x))
		for i, elem := range x {
			cp[i] = cloneValue(elem)
		}
		return cp
	default:
		return v
	}
}
