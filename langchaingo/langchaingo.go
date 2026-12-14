// Package langchaingo provides zero-dependency LangChainGo-compatible Wikipedia
// agent tools backed by WikiVectors.
//
// Every tool returned by this package implements [Tool], which matches
// github.com/tmc/langchaingo/tools.Tool (`Name() string`, `Description() string`,
// `Call(ctx context.Context, input string) (string, error)`) using only the Go
// standard library. You can pass individual tools directly into any LangChainGo
// agent, or construct a typed slice in one line with [NewToolsFor]:
//
//	import (
//		lctools "github.com/tmc/langchaingo/tools"
//		wikivectors "github.com/wikivectors/wikivectors-go"
//		wvlc "github.com/wikivectors/wikivectors-go/langchaingo"
//	)
//
//	wv, _ := wikivectors.New("") // reads WIKIVECTORS_KEY
//	agentTools, _ := wvlc.NewToolsFor[lctools.Tool](wv, wvlc.WithLimit(3))
//
// Each tool accepts either plain text (ideal for ReAct / OneShot and
// OpenAIFunctions agents) or a JSON object matching the underlying tool schema.
//
// Wikipedia text returned by the tools is licensed under CC BY-SA 4.0: cite the
// URL or permalink returned with each result.
package langchaingo

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	wikivectors "github.com/wikivectors/wikivectors-go"
	"github.com/wikivectors/wikivectors-go/tools"
)

const (
	// ToolSearchWikipedia searches current English Wikipedia paragraphs by meaning.
	ToolSearchWikipedia = tools.ToolSearchWikipedia
	// ToolGetWikipediaPages looks up Wikipedia pages by exact title.
	ToolGetWikipediaPages = tools.ToolGetWikipediaPages
	// ToolAnswerWikipediaQuestion returns a short cited answer from Wikipedia.
	ToolAnswerWikipediaQuestion = tools.ToolAnswerWikipediaQuestion
	// ToolCheckWikipediaClaims checks 1 to 10 typed claims in parallel.
	ToolCheckWikipediaClaims = tools.ToolCheckWikipediaClaims
	// ToolGetWikipediaPageFacts reads structured infobox facts for a Wikipedia page.
	ToolGetWikipediaPageFacts = tools.ToolGetWikipediaPageFacts
)

// ToolNames returns all five supported agent tool names in canonical order.
func ToolNames() []string {
	return tools.ToolNames()
}

// Tool matches github.com/tmc/langchaingo/tools.Tool without importing langchaingo.
type Tool interface {
	Name() string
	Description() string
	Call(ctx context.Context, input string) (string, error)
}

// Option customizes tools created by this package.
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

// WithOnly restricts the enabled tools returned by [NewTools] or [NewToolsFor]
// to the listed tool names, in the given order.
func WithOnly(names ...string) Option {
	return func(cfg *config) {
		cfg.only = append([]string(nil), names...)
		cfg.hasOnly = true
	}
}

// WithClientOptions passes options to wikivectors.New when a constructor is
// called with a nil client.
func WithClientOptions(opts ...wikivectors.Option) Option {
	return func(cfg *config) {
		cfg.clientOpts = append(cfg.clientOpts, opts...)
	}
}

// WikiTool is a single WikiVectors agent tool implementing [Tool] (and
// therefore github.com/tmc/langchaingo/tools.Tool). It is safe for concurrent use.
type WikiTool struct {
	name        string
	description string
	runner      *tools.Tools
}

var _ Tool = (*WikiTool)(nil)

// Name returns the tool's canonical name.
func (w *WikiTool) Name() string {
	return w.name
}

// Description returns instructions for the agent describing what the tool does
// and what input formats it accepts.
func (w *WikiTool) Description() string {
	return w.description
}

// Call executes the tool with either plain text or a JSON input string and
// returns a compact, citation-preserving JSON result.
func (w *WikiTool) Call(ctx context.Context, input string) (string, error) {
	cleaned := unwrapInput(input)
	if cleaned == "" {
		return "", fmt.Errorf("%s: input must not be empty", w.name)
	}

	args, err := normalizeInput(w.name, cleaned)
	if err != nil {
		return "", err
	}
	return w.runner.CallJSON(ctx, w.name, args)
}

// NewTools builds all five WikiVectors agent tools (or the subset named by
// [WithOnly]). If client is nil, a client is created with wikivectors.New("")
// (reading WIKIVECTORS_KEY from the environment).
func NewTools(client *wikivectors.Client, opts ...Option) ([]Tool, error) {
	var cfg config
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	var toolOpts []tools.Option
	if cfg.hasLimit {
		toolOpts = append(toolOpts, tools.WithLimit(cfg.limit))
	}
	if cfg.hasOnly {
		toolOpts = append(toolOpts, tools.WithOnly(cfg.only...))
	}
	if len(cfg.clientOpts) > 0 {
		toolOpts = append(toolOpts, tools.WithClientOptions(cfg.clientOpts...))
	}

	runner, err := tools.New(client, toolOpts...)
	if err != nil {
		return nil, err
	}

	names := runner.Names()
	out := make([]Tool, 0, len(names))
	for _, name := range names {
		out = append(out, &WikiTool{
			name:        name,
			description: toolDescription(name, runner.Limit()),
			runner:      runner,
		})
	}
	return out, nil
}

// As converts a slice of [Tool] into a slice of any compatible interface T
// (such as github.com/tmc/langchaingo/tools.Tool). Returns an error if T
// requires additional methods not implemented by the tools.
func As[T Tool](in []Tool) ([]T, error) {
	out := make([]T, len(in))
	var zero T
	for i, item := range in {
		converted, ok := any(item).(T)
		if !ok {
			return nil, fmt.Errorf("langchaingo: %T does not implement %T", item, zero)
		}
		out[i] = converted
	}
	return out, nil
}

// NewToolsFor builds the enabled WikiVectors tools and returns them directly as
// []T (for example, langchaingo.NewToolsFor[lctools.Tool](wv)).
func NewToolsFor[T Tool](client *wikivectors.Client, opts ...Option) ([]T, error) {
	raw, err := NewTools(client, opts...)
	if err != nil {
		return nil, err
	}
	return As[T](raw)
}

func newSingleTool(name string, client *wikivectors.Client, opts ...Option) (*WikiTool, error) {
	combined := append([]Option(nil), opts...)
	combined = append(combined, WithOnly(name))
	list, err := NewTools(client, combined...)
	if err != nil {
		return nil, err
	}
	if len(list) != 1 {
		return nil, fmt.Errorf("langchaingo: failed to build %s", name)
	}
	return list[0].(*WikiTool), nil
}

// NewSearchTool builds the search_wikipedia tool.
func NewSearchTool(client *wikivectors.Client, opts ...Option) (*WikiTool, error) {
	return newSingleTool(ToolSearchWikipedia, client, opts...)
}

// NewGetPagesTool builds the get_wikipedia_pages tool.
func NewGetPagesTool(client *wikivectors.Client, opts ...Option) (*WikiTool, error) {
	return newSingleTool(ToolGetWikipediaPages, client, opts...)
}

// NewAnswerTool builds the answer_wikipedia_question tool.
func NewAnswerTool(client *wikivectors.Client, opts ...Option) (*WikiTool, error) {
	return newSingleTool(ToolAnswerWikipediaQuestion, client, opts...)
}

// NewCheckClaimsTool builds the check_wikipedia_claims tool.
func NewCheckClaimsTool(client *wikivectors.Client, opts ...Option) (*WikiTool, error) {
	return newSingleTool(ToolCheckWikipediaClaims, client, opts...)
}

// NewGetPageFactsTool builds the get_wikipedia_page_facts tool.
func NewGetPageFactsTool(client *wikivectors.Client, opts ...Option) (*WikiTool, error) {
	return newSingleTool(ToolGetWikipediaPageFacts, client, opts...)
}

func toolDescription(name string, defaultLimit int) string {
	switch name {
	case ToolSearchWikipedia:
		return fmt.Sprintf(
			"Search current English Wikipedia paragraphs by meaning (updated within the hour). "+
				"Returns ranked passages with titles, URLs, and revision permalinks (CC BY-SA 4.0). "+
				"Input: a plain-text search query, or JSON {\"query\": \"...\", \"limit\": %d}.",
			defaultLimit,
		)
	case ToolGetWikipediaPages:
		return "Fetch lead text and metadata for 1 to 20 English Wikipedia pages by title (follows redirects). " +
			"Input: one page title, multiple titles separated by newlines or '|', a JSON array of titles, or JSON {\"titles\": [\"Ada Lovelace\"]}."
	case ToolAnswerWikipediaQuestion:
		return "Get a short cited answer to a factual question from current English Wikipedia, or no answer if Wikipedia does not say. " +
			"Input: a plain-text question, or JSON {\"question\": \"...\"}."
	case ToolCheckWikipediaClaims:
		return "Fact-check 1 to 10 claims or questions against current English Wikipedia in parallel, returning typed answers with sources. " +
			"Input: one yes/no claim per line, a JSON array of check objects, or JSON {\"checks\": [{\"name\": \"born\", \"question\": \"...\", \"type\": \"number\"}]}."
	case ToolGetWikipediaPageFacts:
		return "Read structured infobox facts (dates, population, officeholders, etc.) for a single English Wikipedia page. " +
			"Input: a page title, or JSON {\"title\": \"Tokyo\", \"as_of\": \"2020-06-01\"}."
	default:
		return ""
	}
}

// unwrapInput trims whitespace and unquotes a single JSON string literal
// (common when ReAct agents emit Action Input: "Ada Lovelace").
func unwrapInput(input string) string {
	s := strings.TrimSpace(input)
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		var unquoted string
		if err := json.Unmarshal([]byte(s), &unquoted); err == nil {
			s = strings.TrimSpace(unquoted)
		}
	}
	return s
}

func normalizeInput(name, input string) (map[string]any, error) {
	switch name {
	case ToolSearchWikipedia:
		return normalizeSearchInput(input)
	case ToolGetWikipediaPages:
		return normalizePagesInput(input)
	case ToolAnswerWikipediaQuestion:
		return normalizeAnswerInput(input)
	case ToolCheckWikipediaClaims:
		return normalizeChecksInput(input)
	case ToolGetWikipediaPageFacts:
		return normalizeFactsInput(input)
	default:
		return nil, fmt.Errorf("langchaingo: unknown tool %q", name)
	}
}

func normalizeSearchInput(input string) (map[string]any, error) {
	if strings.HasPrefix(input, "{") {
		var obj map[string]any
		if err := json.Unmarshal([]byte(input), &obj); err != nil {
			return nil, fmt.Errorf("%s: invalid JSON input: %w", ToolSearchWikipedia, err)
		}
		if _, hasQuery := obj["query"]; !hasQuery {
			if q, ok := obj["q"]; ok {
				obj["query"] = q
				delete(obj, "q")
			}
		}
		return obj, nil
	}
	return map[string]any{"query": input}, nil
}

func normalizePagesInput(input string) (map[string]any, error) {
	if strings.HasPrefix(input, "{") {
		var obj map[string]any
		if err := json.Unmarshal([]byte(input), &obj); err != nil {
			return nil, fmt.Errorf("%s: invalid JSON input: %w", ToolGetWikipediaPages, err)
		}
		if _, hasTitles := obj["titles"]; !hasTitles {
			if title, ok := obj["title"]; ok {
				obj["titles"] = []any{title}
				delete(obj, "title")
			}
		}
		return obj, nil
	}
	if strings.HasPrefix(input, "[") {
		var arr []any
		if err := json.Unmarshal([]byte(input), &arr); err != nil {
			return nil, fmt.Errorf("%s: invalid JSON array input: %w", ToolGetWikipediaPages, err)
		}
		return map[string]any{"titles": arr}, nil
	}

	var titles []any
	for _, line := range strings.Split(input, "\n") {
		for _, part := range strings.Split(line, "|") {
			t := strings.TrimSpace(part)
			if t != "" {
				titles = append(titles, t)
			}
		}
	}
	if len(titles) == 0 {
		return nil, fmt.Errorf("%s: provide at least one Wikipedia page title", ToolGetWikipediaPages)
	}
	return map[string]any{"titles": titles}, nil
}

func normalizeAnswerInput(input string) (map[string]any, error) {
	if strings.HasPrefix(input, "{") {
		var obj map[string]any
		if err := json.Unmarshal([]byte(input), &obj); err != nil {
			return nil, fmt.Errorf("%s: invalid JSON input: %w", ToolAnswerWikipediaQuestion, err)
		}
		if _, hasQ := obj["question"]; !hasQ {
			if q, ok := obj["query"]; ok {
				obj["question"] = q
				delete(obj, "query")
			}
		}
		return obj, nil
	}
	return map[string]any{"question": input}, nil
}

func normalizeChecksInput(input string) (map[string]any, error) {
	if strings.HasPrefix(input, "{") {
		var obj map[string]any
		if err := json.Unmarshal([]byte(input), &obj); err != nil {
			return nil, fmt.Errorf("%s: invalid JSON input: %w", ToolCheckWikipediaClaims, err)
		}
		if rawList, ok := obj["checks"].([]any); ok {
			if len(rawList) > 10 {
				return nil, fmt.Errorf("%s: at most 10 checks per call (got %d)", ToolCheckWikipediaClaims, len(rawList))
			}
			obj["checks"] = coerceCheckItems(rawList)
		}
		return obj, nil
	}
	if strings.HasPrefix(input, "[") {
		var arr []any
		if err := json.Unmarshal([]byte(input), &arr); err != nil {
			return nil, fmt.Errorf("%s: invalid JSON array input: %w", ToolCheckWikipediaClaims, err)
		}
		if len(arr) > 10 {
			return nil, fmt.Errorf("%s: at most 10 checks per call (got %d)", ToolCheckWikipediaClaims, len(arr))
		}
		return map[string]any{"checks": coerceCheckItems(arr)}, nil
	}

	var checks []any
	for _, rawLine := range strings.Split(input, "\n") {
		line := stripBulletPrefix(strings.TrimSpace(rawLine))
		if line == "" {
			continue
		}
		checks = append(checks, map[string]any{
			"name":     fmt.Sprintf("check_%d", len(checks)+1),
			"question": line,
			"type":     string(wikivectors.CheckYesNo),
		})
	}
	if len(checks) == 0 {
		return nil, fmt.Errorf("%s: provide 1 to 10 claims or questions", ToolCheckWikipediaClaims)
	}
	if len(checks) > 10 {
		return nil, fmt.Errorf("%s: at most 10 checks per call (got %d)", ToolCheckWikipediaClaims, len(checks))
	}
	return map[string]any{"checks": checks}, nil
}

func coerceCheckItems(items []any) []any {
	out := make([]any, 0, len(items))
	for i, item := range items {
		if s, ok := item.(string); ok {
			out = append(out, map[string]any{
				"name":     fmt.Sprintf("check_%d", i+1),
				"question": strings.TrimSpace(s),
				"type":     string(wikivectors.CheckYesNo),
			})
			continue
		}
		out = append(out, item)
	}
	return out
}

func stripBulletPrefix(line string) string {
	for _, prefix := range []string{"- ", "* ", "• "} {
		if strings.HasPrefix(line, prefix) {
			return strings.TrimSpace(strings.TrimPrefix(line, prefix))
		}
	}
	// Strip numbered list prefix like "1. " or "2) ".
	i := 0
	for i < len(line) && line[i] >= '0' && line[i] <= '9' {
		i++
	}
	if i > 0 && i+1 < len(line) && (line[i] == '.' || line[i] == ')') && line[i+1] == ' ' {
		return strings.TrimSpace(line[i+2:])
	}
	return line
}

func normalizeFactsInput(input string) (map[string]any, error) {
	if strings.HasPrefix(input, "{") {
		var obj map[string]any
		if err := json.Unmarshal([]byte(input), &obj); err != nil {
			return nil, fmt.Errorf("%s: invalid JSON input: %w", ToolGetWikipediaPageFacts, err)
		}
		if _, hasTitle := obj["title"]; !hasTitle {
			if p, ok := obj["page"]; ok {
				obj["title"] = p
				delete(obj, "page")
			}
		}
		return obj, nil
	}
	return map[string]any{"title": input}, nil
}
