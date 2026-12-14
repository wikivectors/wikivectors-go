// Package genkit provides Firebase Genkit for Go (github.com/firebase/genkit/go)
// Wikipedia integrations backed by WikiVectors: an [api.Plugin], a
// [ai.RetrieverAction] for RAG flows, and all five WikiVectors agent tools
// for [genkit.Generate].
//
// Register everything at once with [Plugin]:
//
//	import (
//		"github.com/firebase/genkit/go/ai"
//		"github.com/firebase/genkit/go/genkit"
//		wvgenkit "github.com/wikivectors/wikivectors-go/genkit"
//	)
//
//	g := genkit.Init(ctx, genkit.WithPlugins(
//		&wvgenkit.Plugin{K: 5, Limit: 5}, // reads WIKIVECTORS_KEY
//	))
//
//	// Retrieve Wikipedia paragraphs with citations
//	retResp, _ := genkit.Retrieve(ctx, g,
//		ai.WithRetriever(wvgenkit.RetrieverRef(nil)),
//		ai.WithTextDocs("Who won the 2026 FIFA World Cup?"),
//	)
//
//	// Or let a model call all five Wikipedia agent tools
//	resp, _ := genkit.Generate(ctx, g,
//		ai.WithModel(model),
//		ai.WithPrompt("Who won the 2026 FIFA World Cup?"),
//		ai.WithTools(wvgenkit.ToolRefs()...),
//	)
//
// Or pass standalone tools directly without registering the plugin:
//
//	wv, _ := wikivectors.New("") // reads WIKIVECTORS_KEY
//	agentTools, _ := wvgenkit.NewTools(wv, wvgenkit.WithLimit(3))
//	resp, _ := genkit.Generate(ctx, g,
//		ai.WithModel(model),
//		ai.WithPrompt("Who won the 2026 FIFA World Cup?"),
//		ai.WithTools(agentTools...),
//	)
//
// Wikipedia text returned by the retriever and tools is licensed under CC BY-SA 4.0:
// cite the URL or permalink returned with each result.
package genkit

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/firebase/genkit/go/ai"
	"github.com/firebase/genkit/go/core/api"
	fg "github.com/firebase/genkit/go/genkit"
	wikivectors "github.com/wikivectors/wikivectors-go"
	"github.com/wikivectors/wikivectors-go/tools"
)

const (
	// Provider is the Genkit plugin name for WikiVectors.
	Provider = "wikivectors"

	// RetrieverName is the default registry name of the WikiVectors Wikipedia retriever.
	RetrieverName = Provider + "/wikipedia"

	defaultRetrieverK = 5
	maxRetrieverK     = 20
	defaultLicense    = "CC BY-SA 4.0"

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

// ToolNames returns all five supported Wikipedia agent tool names in canonical order.
func ToolNames() []string {
	return tools.ToolNames()
}

// ToolRefs returns [ai.ToolRef] references for the named tools, or all five
// WikiVectors agent tools when no names are given. Use this with [ai.WithTools]
// after registering [Plugin] or calling [DefineTools].
func ToolRefs(names ...string) []ai.ToolRef {
	if len(names) == 0 {
		names = ToolNames()
	}
	refs := make([]ai.ToolRef, len(names))
	for i, name := range names {
		refs[i] = ai.ToolName(name)
	}
	return refs
}

// RetrieverConfig holds optional per-call settings passed to [genkit.Retrieve]
// via [ai.WithConfig] or embedded in [RetrieverRef].
type RetrieverConfig struct {
	// K overrides the number of Wikipedia paragraphs returned (1..20).
	K int `json:"k,omitempty"`
	// MaxAgeDays restricts results to Wikipedia pages edited within the last N days.
	MaxAgeDays int `json:"maxAgeDays,omitempty"`
	// MinMatch overrides the minimum rerank match score passed to /v1/search (0..1).
	MinMatch *float64 `json:"minMatch,omitempty"`
}

// RetrieverRef returns an [ai.RetrieverRef] targeting the default
// "wikivectors/wikipedia" retriever registered by [Plugin] or [DefineRetriever].
// Pass nil for default settings, or a [*RetrieverConfig] to attach default options.
func RetrieverRef(cfg *RetrieverConfig) ai.RetrieverRef {
	if cfg == nil {
		return ai.NewRetrieverRef(RetrieverName, nil)
	}
	return ai.NewRetrieverRef(RetrieverName, cfg)
}

// RetrieverOption customizes the WikiVectors Genkit retriever created by
// [NewRetriever] or [DefineRetriever].
type RetrieverOption func(*retrieverConfig)

type retrieverConfig struct {
	name       string
	k          int
	hasK       bool
	minMatch   *float64
	maxAgeDays int
	clientOpts []wikivectors.Option
}

// WithK sets the default number of Wikipedia paragraphs returned by the retriever
// (clamped to 1..20, default 5). Callers may override this per call via [RetrieverConfig].
func WithK(k int) RetrieverOption {
	return func(cfg *retrieverConfig) {
		cfg.k = k
		cfg.hasK = true
	}
}

// WithMinMatch sets the default minimum rerank match score passed to /v1/search (0..1).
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

// WithRetrieverName sets the Genkit registry name for the retriever
// (default "wikivectors/wikipedia").
func WithRetrieverName(name string) RetrieverOption {
	return func(cfg *retrieverConfig) {
		cfg.name = strings.TrimSpace(name)
	}
}

// WithRetrieverClientOptions passes options to wikivectors.New when [NewRetriever]
// or [DefineRetriever] is called with a nil client.
func WithRetrieverClientOptions(opts ...wikivectors.Option) RetrieverOption {
	return func(cfg *retrieverConfig) {
		cfg.clientOpts = append(cfg.clientOpts, opts...)
	}
}

// NewRetriever builds an unregistered Firebase Genkit [ai.RetrieverAction]
// backed by WikiVectors' /v1/search endpoint. Pass it directly to [ai.WithRetriever]
// or return it from a plugin's Init method.
// If client is nil, one is created with wikivectors.New("") (reading WIKIVECTORS_KEY).
func NewRetriever(client *wikivectors.Client, opts ...RetrieverOption) (*ai.RetrieverAction, error) {
	name, retOpts, fn, err := buildRetrieverSpec(client, opts...)
	if err != nil {
		return nil, err
	}
	return ai.NewRetrieverAction(name, retOpts, fn), nil
}

// DefineRetriever builds and registers the WikiVectors Wikipedia retriever on g.
// If client is nil, one is created with wikivectors.New("") (reading WIKIVECTORS_KEY).
func DefineRetriever(g *fg.Genkit, client *wikivectors.Client, opts ...RetrieverOption) (*ai.RetrieverAction, error) {
	if g == nil {
		return nil, errors.New("wikivectors/genkit: genkit instance must not be nil")
	}
	name, retOpts, fn, err := buildRetrieverSpec(client, opts...)
	if err != nil {
		return nil, err
	}
	return fg.DefineRetrieverAction(g, name, retOpts, fn), nil
}

func buildRetrieverSpec(client *wikivectors.Client, opts ...RetrieverOption) (string, *ai.RetrieverOptions, ai.RetrieverActionFunc[RetrieverConfig], error) {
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
			return "", nil, nil, err
		}
	}
	name := cfg.name
	if name == "" {
		name = RetrieverName
	}
	defaultK := defaultRetrieverK
	if cfg.hasK {
		defaultK = clampRetrieverK(cfg.k)
	}
	defaultMaxAge := cfg.maxAgeDays
	var defaultMinMatch *float64
	if cfg.minMatch != nil {
		v := *cfg.minMatch
		defaultMinMatch = &v
	}

	retOpts := &ai.RetrieverOptions{
		Label: "WikiVectors Wikipedia",
		Supports: &ai.RetrieverSupports{
			Media: false,
		},
	}

	fn := func(ctx context.Context, req *ai.RetrieverRequest, callCfg RetrieverConfig) (*ai.RetrieverResponse, error) {
		query := extractDocumentText(req)
		if query == "" {
			return nil, errors.New("wikivectors/genkit: retriever query document must contain non-empty text")
		}

		limit := defaultK
		if callCfg.K > 0 {
			limit = clampRetrieverK(callCfg.K)
		}
		maxAge := defaultMaxAge
		if callCfg.MaxAgeDays > 0 {
			maxAge = callCfg.MaxAgeDays
		}
		minMatch := defaultMinMatch
		if callCfg.MinMatch != nil {
			v := *callCfg.MinMatch
			minMatch = &v
		}

		resp, err := client.Search(ctx, query, &wikivectors.SearchOptions{
			Limit:      limit,
			MinMatch:   minMatch,
			MaxAgeDays: maxAge,
		})
		if err != nil {
			return nil, err
		}

		docs := make([]*ai.Document, 0, len(resp.Results))
		for _, p := range resp.Results {
			docs = append(docs, passageToDocument(p))
		}
		return &ai.RetrieverResponse{Documents: docs}, nil
	}

	return name, retOpts, fn, nil
}

func extractDocumentText(req *ai.RetrieverRequest) string {
	if req == nil || req.Query == nil {
		return ""
	}
	var sb strings.Builder
	for _, part := range req.Query.Content {
		if part == nil || part.Text == "" {
			continue
		}
		if sb.Len() > 0 {
			sb.WriteByte('\n')
		}
		sb.WriteString(part.Text)
	}
	return strings.TrimSpace(sb.String())
}

func clampRetrieverK(k int) int {
	if k < 1 {
		return 1
	}
	if k > maxRetrieverK {
		return maxRetrieverK
	}
	return k
}

func passageToDocument(p wikivectors.Passage) *ai.Document {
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
	return ai.DocumentFromText(p.Text, meta)
}

// Option customizes Genkit Wikipedia agent tools created by [NewTools],
// [NewToolActions], [DefineTools], and the single-tool constructors.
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

// WithOnly restricts the enabled tools to the listed tool names, in the given order.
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

type builtToolSpec struct {
	name   string
	desc   string
	schema map[string]any
	fn     ai.ToolFunc[any, map[string]any]
}

func buildToolSpecs(client *wikivectors.Client, opts ...Option) ([]builtToolSpec, error) {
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
	specs := make([]builtToolSpec, 0, len(oai))
	for _, item := range oai {
		toolName := item.Function.Name
		specs = append(specs, builtToolSpec{
			name:   toolName,
			desc:   item.Function.Description,
			schema: item.Function.Parameters,
			fn: func(ctx *ai.ToolContext, input any) (map[string]any, error) {
				return runner.Call(ctx, toolName, input)
			},
		})
	}
	return specs, nil
}

func newToolActionList(client *wikivectors.Client, opts ...Option) ([]*ai.ToolAction[any, map[string]any], error) {
	specs, err := buildToolSpecs(client, opts...)
	if err != nil {
		return nil, err
	}
	out := make([]*ai.ToolAction[any, map[string]any], 0, len(specs))
	for _, spec := range specs {
		out = append(out, ai.NewTool(spec.name, spec.desc, spec.fn, ai.WithInputSchema(spec.schema)))
	}
	return out, nil
}

// NewToolActions builds all five WikiVectors Wikipedia agent tools (or the subset
// selected by [WithOnly]) as unregistered [ai.Tool] values.
// If client is nil, one is created with wikivectors.New("") (reading WIKIVECTORS_KEY).
func NewToolActions(client *wikivectors.Client, opts ...Option) ([]ai.Tool, error) {
	actions, err := newToolActionList(client, opts...)
	if err != nil {
		return nil, err
	}
	out := make([]ai.Tool, len(actions))
	for i, a := range actions {
		out[i] = a
	}
	return out, nil
}

// NewTools builds all five WikiVectors Wikipedia agent tools (or the subset
// selected by [WithOnly]) as [ai.ToolRef] values ready to unpack directly into
// [ai.WithTools] (e.g. ai.WithTools(agentTools...)). Every element is a runnable
// [ai.Tool] that Genkit auto-registers for the duration of the generation call.
// If client is nil, one is created with wikivectors.New("") (reading WIKIVECTORS_KEY).
func NewTools(client *wikivectors.Client, opts ...Option) ([]ai.ToolRef, error) {
	actions, err := newToolActionList(client, opts...)
	if err != nil {
		return nil, err
	}
	out := make([]ai.ToolRef, len(actions))
	for i, a := range actions {
		out[i] = a
	}
	return out, nil
}

// DefineTools builds and registers all five WikiVectors Wikipedia agent tools
// (or the subset selected by [WithOnly]) on g and returns them as [ai.ToolRef]
// values ready for [ai.WithTools].
// If client is nil, one is created with wikivectors.New("") (reading WIKIVECTORS_KEY).
func DefineTools(g *fg.Genkit, client *wikivectors.Client, opts ...Option) ([]ai.ToolRef, error) {
	if g == nil {
		return nil, errors.New("wikivectors/genkit: genkit instance must not be nil")
	}
	specs, err := buildToolSpecs(client, opts...)
	if err != nil {
		return nil, err
	}
	out := make([]ai.ToolRef, 0, len(specs))
	for _, spec := range specs {
		t := fg.DefineTool(g, spec.name, spec.desc, spec.fn, ai.WithInputSchema(spec.schema))
		out = append(out, t)
	}
	return out, nil
}

// NewSearchTool returns the search_wikipedia Genkit tool.
func NewSearchTool(client *wikivectors.Client, opts ...Option) (ai.Tool, error) {
	return newSingleTool(client, ToolSearchWikipedia, opts...)
}

// NewPagesTool returns the get_wikipedia_pages Genkit tool.
func NewPagesTool(client *wikivectors.Client, opts ...Option) (ai.Tool, error) {
	return newSingleTool(client, ToolGetWikipediaPages, opts...)
}

// NewAnswerTool returns the answer_wikipedia_question Genkit tool.
func NewAnswerTool(client *wikivectors.Client, opts ...Option) (ai.Tool, error) {
	return newSingleTool(client, ToolAnswerWikipediaQuestion, opts...)
}

// NewChecksTool returns the check_wikipedia_claims Genkit tool.
func NewChecksTool(client *wikivectors.Client, opts ...Option) (ai.Tool, error) {
	return newSingleTool(client, ToolCheckWikipediaClaims, opts...)
}

// NewFactsTool returns the get_wikipedia_page_facts Genkit tool.
func NewFactsTool(client *wikivectors.Client, opts ...Option) (ai.Tool, error) {
	return newSingleTool(client, ToolGetWikipediaPageFacts, opts...)
}

func newSingleTool(client *wikivectors.Client, name string, opts ...Option) (ai.Tool, error) {
	allOpts := make([]Option, 0, len(opts)+1)
	allOpts = append(allOpts, opts...)
	allOpts = append(allOpts, WithOnly(name))
	list, err := NewToolActions(client, allOpts...)
	if err != nil {
		return nil, err
	}
	if len(list) != 1 {
		return nil, fmt.Errorf("wikivectors/genkit: failed to construct tool %q", name)
	}
	return list[0], nil
}

// Plugin is a Firebase Genkit [api.Plugin] that registers the WikiVectors
// Wikipedia retriever ("wikivectors/wikipedia") and all five WikiVectors
// Wikipedia agent tools when passed to [genkit.WithPlugins].
type Plugin struct {
	// Client is an optional pre-configured WikiVectors client. If nil, Init
	// constructs one with APIKey (or WIKIVECTORS_KEY), BaseURL, and ClientOptions.
	Client *wikivectors.Client
	// APIKey is an optional WikiVectors API key (defaults to WIKIVECTORS_KEY).
	APIKey string
	// BaseURL overrides the WikiVectors API base URL (defaults to https://wikivectors.com).
	BaseURL string
	// ClientOptions are forwarded to wikivectors.New when Client is nil.
	ClientOptions []wikivectors.Option

	// K sets the default number of Wikipedia paragraphs returned by the retriever (1..20, default 5).
	K int
	// Limit sets the default number of paragraphs returned by search_wikipedia (1..10, default 5).
	Limit int
	// MaxAgeDays restricts retriever results to Wikipedia pages edited in the last N days.
	MaxAgeDays int
	// MinMatch sets the default minimum rerank match score for the retriever (0..1).
	MinMatch *float64
	// RetrieverName overrides the retriever registry name (default "wikivectors/wikipedia").
	RetrieverName string
	// Only restricts the registered agent tools to the listed tool names, in order.
	Only []string
	// SkipRetriever disables registering the retriever when true.
	SkipRetriever bool
	// SkipTools disables registering the five agent tools when true.
	SkipTools bool
}

var _ api.Plugin = (*Plugin)(nil)

// Name returns the Genkit plugin name ("wikivectors").
func (p *Plugin) Name() string {
	return Provider
}

// Init constructs and returns the WikiVectors retriever and agent tool actions
// for Genkit to register during [genkit.Init].
func (p *Plugin) Init(_ context.Context) []api.Action {
	client := p.Client
	if client == nil {
		var cOpts []wikivectors.Option
		if p.BaseURL != "" {
			cOpts = append(cOpts, wikivectors.WithBaseURL(p.BaseURL))
		}
		cOpts = append(cOpts, p.ClientOptions...)
		var err error
		client, err = wikivectors.New(p.APIKey, cOpts...)
		if err != nil {
			panic(fmt.Errorf("wikivectors/genkit: %w", err))
		}
	}

	var actions []api.Action

	if !p.SkipRetriever {
		var rOpts []RetrieverOption
		if p.K > 0 {
			rOpts = append(rOpts, WithK(p.K))
		}
		if p.MaxAgeDays > 0 {
			rOpts = append(rOpts, WithMaxAgeDays(p.MaxAgeDays))
		}
		if p.MinMatch != nil {
			rOpts = append(rOpts, WithMinMatch(*p.MinMatch))
		}
		if p.RetrieverName != "" {
			rOpts = append(rOpts, WithRetrieverName(p.RetrieverName))
		}
		ret, err := NewRetriever(client, rOpts...)
		if err != nil {
			panic(fmt.Errorf("wikivectors/genkit: %w", err))
		}
		actions = append(actions, ret)
	}

	if !p.SkipTools {
		var tOpts []Option
		if p.Limit > 0 {
			tOpts = append(tOpts, WithLimit(p.Limit))
		}
		if len(p.Only) > 0 {
			tOpts = append(tOpts, WithOnly(p.Only...))
		}
		toolActions, err := newToolActionList(client, tOpts...)
		if err != nil {
			panic(fmt.Errorf("wikivectors/genkit: %w", err))
		}
		for _, a := range toolActions {
			actions = append(actions, a)
		}
	}

	return actions
}
