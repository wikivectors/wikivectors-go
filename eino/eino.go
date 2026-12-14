// Package eino provides CloudWeGo Eino (github.com/cloudwego/eino) Wikipedia
// components backed by WikiVectors: a [retriever.Retriever] for RAG pipelines
// and graphs, and all five WikiVectors agent tools implementing
// [tool.InvokableTool] for [compose.ToolsNode] and ReAct agents.
//
// Use the retriever standalone or inside an Eino Graph:
//
//	import (
//		"github.com/cloudwego/eino/components/retriever"
//		wikivectors "github.com/wikivectors/wikivectors-go"
//		wveino "github.com/wikivectors/wikivectors-go/eino"
//	)
//
//	wv, _ := wikivectors.New("") // reads WIKIVECTORS_KEY
//	ret, _ := wveino.NewRetriever(wv, wveino.WithTopK(5))
//	docs, _ := ret.Retrieve(ctx, "Who won the 2026 FIFA World Cup?", retriever.WithTopK(3))
//
// Or attach all five Wikipedia agent tools to a ReAct agent or ToolsNode:
//
//	import (
//		"github.com/cloudwego/eino/compose"
//		"github.com/cloudwego/eino/flow/agent/react"
//		wikivectors "github.com/wikivectors/wikivectors-go"
//		wveino "github.com/wikivectors/wikivectors-go/eino"
//	)
//
//	wv, _ := wikivectors.New("") // reads WIKIVECTORS_KEY
//	agentTools, _ := wveino.NewTools(wv, wveino.WithLimit(3))
//	ag, _ := react.NewAgent(ctx, &react.AgentConfig{
//		ToolCallingModel: chatModel,
//		ToolsConfig:      compose.ToolsNodeConfig{Tools: agentTools},
//	})
//
// Wikipedia text returned by the retriever and tools is licensed under CC BY-SA 4.0:
// cite the URL or permalink returned with each result.
package eino

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/cloudwego/eino/callbacks"
	"github.com/cloudwego/eino/components"
	"github.com/cloudwego/eino/components/retriever"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
	"github.com/eino-contrib/jsonschema"
	wikivectors "github.com/wikivectors/wikivectors-go"
	"github.com/wikivectors/wikivectors-go/tools"
)

const (
	// ComponentType is the Eino component type name reported via components.Typer.
	ComponentType = "WikiVectors"

	defaultTopK     = 5
	maxRetrieverTop = 20
	defaultLicense  = "CC BY-SA 4.0"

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

// RetrieverOption customizes a [Retriever] created by [NewRetriever].
type RetrieverOption func(*retrieverConfig)

type retrieverConfig struct {
	topK           int
	hasTopK        bool
	minMatch       *float64
	maxAgeDays     int
	scoreThreshold *float64
	clientOpts     []wikivectors.Option
}

// WithTopK sets the default number of Wikipedia paragraphs returned by [Retriever.Retrieve]
// (clamped to 1..20, default 5). Callers may override this per call with [retriever.WithTopK].
func WithTopK(k int) RetrieverOption {
	return func(cfg *retrieverConfig) {
		cfg.topK = k
		cfg.hasTopK = true
	}
}

// WithMinMatch sets the minimum rerank match score passed to /v1/search (0..1).
func WithMinMatch(score float64) RetrieverOption {
	return func(cfg *retrieverConfig) {
		v := score
		cfg.minMatch = &v
	}
}

// WithMaxAgeDays keeps only results from Wikipedia pages edited in the last N days.
func WithMaxAgeDays(days int) RetrieverOption {
	return func(cfg *retrieverConfig) {
		cfg.maxAgeDays = days
	}
}

// WithScoreThreshold sets a default minimum relevance score; passages scoring
// below the threshold are excluded from [Retriever.Retrieve] results. Callers
// may override this per call with [retriever.WithScoreThreshold].
func WithScoreThreshold(threshold float64) RetrieverOption {
	return func(cfg *retrieverConfig) {
		v := threshold
		cfg.scoreThreshold = &v
	}
}

// WithRetrieverClientOptions passes options to wikivectors.New when [NewRetriever]
// is called with a nil client.
func WithRetrieverClientOptions(opts ...wikivectors.Option) RetrieverOption {
	return func(cfg *retrieverConfig) {
		cfg.clientOpts = append(cfg.clientOpts, opts...)
	}
}

// Retriever implements CloudWeGo Eino's [retriever.Retriever] against WikiVectors'
// /v1/search endpoint. It is safe for concurrent use.
type Retriever struct {
	wv             *wikivectors.Client
	topK           int
	minMatch       *float64
	maxAgeDays     int
	scoreThreshold *float64
}

var (
	_ retriever.Retriever = (*Retriever)(nil)
	_ components.Typer    = (*Retriever)(nil)
	_ components.Checker  = (*Retriever)(nil)
)

// NewRetriever creates an Eino [retriever.Retriever] backed by WikiVectors.
// If client is nil, one is created with wikivectors.New("") (reading WIKIVECTORS_KEY).
func NewRetriever(client *wikivectors.Client, opts ...RetrieverOption) (*Retriever, error) {
	var cfg retrieverConfig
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
	topK := defaultTopK
	if cfg.hasTopK {
		topK = clampRetrieverTopK(cfg.topK)
	}
	return &Retriever{
		wv:             client,
		topK:           topK,
		minMatch:       cfg.minMatch,
		maxAgeDays:     cfg.maxAgeDays,
		scoreThreshold: cfg.scoreThreshold,
	}, nil
}

// GetType reports the component type name for Eino DevOps tooling and callbacks.
func (r *Retriever) GetType() string {
	return ComponentType
}

// IsCallbacksEnabled reports that Retriever emits Eino retriever callbacks directly.
func (r *Retriever) IsCallbacksEnabled() bool {
	return true
}

// Retrieve searches current English Wikipedia for query and returns ranked
// [schema.Document] values with Wikipedia URL, permalink, revision ID, and
// CC BY-SA 4.0 attribution metadata.
func (r *Retriever) Retrieve(ctx context.Context, query string, opts ...retriever.Option) ([]*schema.Document, error) {
	baseTopK := r.topK
	var baseThreshold *float64
	if r.scoreThreshold != nil {
		v := *r.scoreThreshold
		baseThreshold = &v
	}
	common := retriever.GetCommonOptions(&retriever.Options{
		TopK:           &baseTopK,
		ScoreThreshold: baseThreshold,
	}, opts...)

	limit := baseTopK
	if common.TopK != nil {
		limit = clampRetrieverTopK(*common.TopK)
	}

	ctx = callbacks.EnsureRunInfo(ctx, r.GetType(), components.ComponentOfRetriever)
	ctx = callbacks.OnStart(ctx, &retriever.CallbackInput{
		Query:          query,
		TopK:           limit,
		ScoreThreshold: common.ScoreThreshold,
	})

	searchOpts := &wikivectors.SearchOptions{
		Limit:      limit,
		MinMatch:   r.minMatch,
		MaxAgeDays: r.maxAgeDays,
	}
	resp, err := r.wv.Search(ctx, query, searchOpts)
	if err != nil {
		callbacks.OnError(ctx, err)
		return nil, err
	}

	docs := make([]*schema.Document, 0, len(resp.Results))
	for i, p := range resp.Results {
		if common.ScoreThreshold != nil && p.Score < *common.ScoreThreshold {
			continue
		}
		docs = append(docs, passageToDocument(p, i))
	}

	callbacks.OnEnd(ctx, &retriever.CallbackOutput{Docs: docs})
	return docs, nil
}

func clampRetrieverTopK(k int) int {
	if k < 1 {
		return 1
	}
	if k > maxRetrieverTop {
		return maxRetrieverTop
	}
	return k
}

func passageToDocument(p wikivectors.Passage, idx int) *schema.Document {
	id := ""
	if p.PassageID != 0 {
		id = strconv.FormatInt(p.PassageID, 10)
	} else {
		id = fmt.Sprintf("%d:%d:%d", p.PageID, p.RevisionID, idx)
	}

	license := p.License
	if license == "" {
		license = defaultLicense
	}

	meta := map[string]any{
		"title":   p.Title,
		"url":     p.URL,
		"license": license,
		"score":   p.Score,
	}
	if p.Section != "" {
		meta["section"] = p.Section
	}
	if p.Permalink != "" {
		meta["permalink"] = p.Permalink
	}
	if p.PageID != 0 {
		meta["page_id"] = p.PageID
	}
	if p.PassageID != 0 {
		meta["passage_id"] = p.PassageID
	}
	if p.RevisionID != 0 {
		meta["revision_id"] = p.RevisionID
	}
	if p.RevisedAt != nil {
		meta["revised_at"] = p.RevisedAt.UTC().Format(time.RFC3339)
	}
	if p.Description != nil && *p.Description != "" {
		meta["description"] = *p.Description
	}
	if p.WikidataID != nil && *p.WikidataID != "" {
		meta["wikidata_id"] = *p.WikidataID
	}
	if p.Attribution != "" {
		meta["attribution"] = p.Attribution
	}

	doc := &schema.Document{
		ID:       id,
		Content:  p.Text,
		MetaData: meta,
	}
	doc.WithScore(p.Score)
	return doc
}

// Option customizes Eino tools created by [NewTools], [NewInvokableTools], and
// the single-tool constructors.
type Option func(*toolConfig)

type toolConfig struct {
	limit      int
	hasLimit   bool
	only       []string
	hasOnly    bool
	clientOpts []wikivectors.Option
}

// WithLimit sets the default number of paragraphs returned by search_wikipedia
// (clamped to 1..10, default 5).
func WithLimit(n int) Option {
	return func(cfg *toolConfig) {
		cfg.limit = n
		cfg.hasLimit = true
	}
}

// WithOnly restricts the enabled tools returned by [NewTools] or [NewInvokableTools]
// to the listed tool names, in the given order.
func WithOnly(names ...string) Option {
	return func(cfg *toolConfig) {
		cfg.only = append([]string(nil), names...)
		cfg.hasOnly = true
	}
}

// WithClientOptions passes options to wikivectors.New when a tool constructor is
// called with a nil client.
func WithClientOptions(opts ...wikivectors.Option) Option {
	return func(cfg *toolConfig) {
		cfg.clientOpts = append(cfg.clientOpts, opts...)
	}
}

// Tool is one WikiVectors Wikipedia agent tool implementing CloudWeGo Eino's
// [tool.InvokableTool] (and [tool.BaseTool]). It is safe for concurrent use.
type Tool struct {
	runner     *tools.Tools
	name       string
	desc       string
	schemaJSON []byte
}

var (
	_ tool.BaseTool      = (*Tool)(nil)
	_ tool.InvokableTool = (*Tool)(nil)
	_ components.Typer   = (*Tool)(nil)
)

// GetType reports the component type name for Eino DevOps tooling.
func (t *Tool) GetType() string {
	return ComponentType
}

// Info returns the Eino [schema.ToolInfo] describing this tool's name,
// description, and JSON Schema parameters.
func (t *Tool) Info(_ context.Context) (*schema.ToolInfo, error) {
	var js jsonschema.Schema
	if err := json.Unmarshal(t.schemaJSON, &js); err != nil {
		return nil, fmt.Errorf("eino: decode schema for %q: %w", t.name, err)
	}
	return &schema.ToolInfo{
		Name:        t.name,
		Desc:        t.desc,
		ParamsOneOf: schema.NewParamsOneOfByJSONSchema(&js),
	}, nil
}

// InvokableRun executes the tool against WikiVectors with JSON-encoded arguments
// and returns a compact, citation-preserving JSON string.
func (t *Tool) InvokableRun(ctx context.Context, argumentsInJSON string, _ ...tool.Option) (string, error) {
	return t.runner.CallJSON(ctx, t.name, argumentsInJSON)
}

// NewInvokableTools builds all five WikiVectors agent tools as Eino
// [tool.InvokableTool] values (or the subset selected by [WithOnly]).
// If client is nil, one is created with wikivectors.New("") (reading WIKIVECTORS_KEY).
func NewInvokableTools(client *wikivectors.Client, opts ...Option) ([]tool.InvokableTool, error) {
	var cfg toolConfig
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

	oai := runner.OpenAIChat()
	out := make([]tool.InvokableTool, 0, len(oai))
	for _, item := range oai {
		raw, err := json.Marshal(item.Function.Parameters)
		if err != nil {
			return nil, fmt.Errorf("eino: encode schema for %q: %w", item.Function.Name, err)
		}
		// Validate schema round-trip eagerly so callers get immediate errors on construction.
		var check jsonschema.Schema
		if err := json.Unmarshal(raw, &check); err != nil {
			return nil, fmt.Errorf("eino: build schema for %q: %w", item.Function.Name, err)
		}
		out = append(out, &Tool{
			runner:     runner,
			name:       item.Function.Name,
			desc:       item.Function.Description,
			schemaJSON: raw,
		})
	}
	return out, nil
}

// NewTools builds all five WikiVectors agent tools as [tool.BaseTool] values
// ready to pass to [compose.ToolsNodeConfig] or [react.AgentConfig].
// Every returned element also implements [tool.InvokableTool].
func NewTools(client *wikivectors.Client, opts ...Option) ([]tool.BaseTool, error) {
	inv, err := NewInvokableTools(client, opts...)
	if err != nil {
		return nil, err
	}
	out := make([]tool.BaseTool, len(inv))
	for i, t := range inv {
		out[i] = t
	}
	return out, nil
}

// NewSearchTool returns the search_wikipedia Eino tool.
func NewSearchTool(client *wikivectors.Client, opts ...Option) (tool.InvokableTool, error) {
	return newSingleTool(client, ToolSearchWikipedia, opts...)
}

// NewPagesTool returns the get_wikipedia_pages Eino tool.
func NewPagesTool(client *wikivectors.Client, opts ...Option) (tool.InvokableTool, error) {
	return newSingleTool(client, ToolGetWikipediaPages, opts...)
}

// NewAnswerTool returns the answer_wikipedia_question Eino tool.
func NewAnswerTool(client *wikivectors.Client, opts ...Option) (tool.InvokableTool, error) {
	return newSingleTool(client, ToolAnswerWikipediaQuestion, opts...)
}

// NewChecksTool returns the check_wikipedia_claims Eino tool.
func NewChecksTool(client *wikivectors.Client, opts ...Option) (tool.InvokableTool, error) {
	return newSingleTool(client, ToolCheckWikipediaClaims, opts...)
}

// NewFactsTool returns the get_wikipedia_page_facts Eino tool.
func NewFactsTool(client *wikivectors.Client, opts ...Option) (tool.InvokableTool, error) {
	return newSingleTool(client, ToolGetWikipediaPageFacts, opts...)
}

func newSingleTool(client *wikivectors.Client, name string, opts ...Option) (tool.InvokableTool, error) {
	allOpts := make([]Option, 0, len(opts)+1)
	allOpts = append(allOpts, opts...)
	allOpts = append(allOpts, WithOnly(name))
	list, err := NewInvokableTools(client, allOpts...)
	if err != nil {
		return nil, err
	}
	if len(list) != 1 {
		return nil, fmt.Errorf("eino: failed to construct tool %q", name)
	}
	return list[0], nil
}
