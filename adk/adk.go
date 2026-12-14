// Package adk provides Google ADK for Go (google.golang.org/adk/v2) Wikipedia
// agent tools and a [tool.Toolset] backed by WikiVectors.
//
// Pass the toolset to an [google.golang.org/adk/v2/agent/llmagent.New] agent via
// Toolsets, or pass individual tools via Tools:
//
//	import (
//		wikivectors "github.com/wikivectors/wikivectors-go"
//		wvadk "github.com/wikivectors/wikivectors-go/adk"
//		"google.golang.org/adk/v2/agent/llmagent"
//		"google.golang.org/adk/v2/tool"
//	)
//
//	wv, _ := wikivectors.New("") // reads WIKIVECTORS_KEY
//	ts, _ := wvadk.NewToolset(wv, wvadk.WithLimit(3))
//	agent, _ := llmagent.New(llmagent.Config{
//		Name:     "wiki_researcher",
//		Model:    model,
//		Toolsets: []tool.Toolset{ts},
//	})
//
// Wikipedia text returned by the tools is licensed under CC BY-SA 4.0: cite the
// URL or permalink returned with each result.
package adk

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
	wikivectors "github.com/wikivectors/wikivectors-go"
	"github.com/wikivectors/wikivectors-go/tools"
	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/adk/v2/tool/functiontool"
)

const (
	// DefaultToolsetName is the default name returned by Toolset.Name.
	DefaultToolsetName = "wikivectors"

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

// Option customizes tools and toolsets created by this package.
type Option func(*config)

type config struct {
	limit               int
	hasLimit            bool
	only                []string
	hasOnly             bool
	clientOpts          []wikivectors.Option
	toolsetName         string
	requireConfirmation bool
}

// WithLimit sets the default number of paragraphs returned by search_wikipedia
// (clamped to 1..10, default 5).
func WithLimit(n int) Option {
	return func(cfg *config) {
		cfg.limit = n
		cfg.hasLimit = true
	}
}

// WithOnly restricts the enabled tools returned by [NewTools] or [NewToolset]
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

// WithToolsetName sets the name returned by [Toolset.Name] (default "wikivectors").
func WithToolsetName(name string) Option {
	return func(cfg *config) {
		cfg.toolsetName = strings.TrimSpace(name)
	}
}

// WithRequireConfirmation enables ADK human-in-the-loop confirmation before
// executing any tool returned by this package.
func WithRequireConfirmation(require bool) Option {
	return func(cfg *config) {
		cfg.requireConfirmation = require
	}
}

// Toolset implements [tool.Toolset] for WikiVectors' five Wikipedia agent tools
// (or a subset selected with [WithOnly]). It is safe for concurrent use.
type Toolset struct {
	name  string
	names []string
	tools []tool.Tool
}

var _ tool.Toolset = (*Toolset)(nil)

// Name returns the toolset's name.
func (ts *Toolset) Name() string {
	return ts.name
}

// Names returns the enabled tool names, in order.
func (ts *Toolset) Names() []string {
	return slices.Clone(ts.names)
}

// Tools returns the tools in this toolset.
func (ts *Toolset) Tools(_ agent.ReadonlyContext) ([]tool.Tool, error) {
	return slices.Clone(ts.tools), nil
}

// NewToolset creates a Google ADK [tool.Toolset] containing all five WikiVectors
// agent tools (or the subset selected by [WithOnly]). If client is nil, a client
// is created with wikivectors.New("") (reading WIKIVECTORS_KEY from the environment).
func NewToolset(client *wikivectors.Client, opts ...Option) (*Toolset, error) {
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

	adkTools, err := buildADKTools(runner, cfg.requireConfirmation)
	if err != nil {
		return nil, err
	}

	name := cfg.toolsetName
	if name == "" {
		name = DefaultToolsetName
	}

	return &Toolset{
		name:  name,
		names: runner.Names(),
		tools: adkTools,
	}, nil
}

// NewTools builds all five WikiVectors tools as Google ADK [tool.Tool] values
// (or the subset selected by [WithOnly]). If client is nil, a client is created
// with wikivectors.New("") (reading WIKIVECTORS_KEY from the environment).
func NewTools(client *wikivectors.Client, opts ...Option) ([]tool.Tool, error) {
	ts, err := NewToolset(client, opts...)
	if err != nil {
		return nil, err
	}
	return ts.Tools(nil)
}

// NewSearchTool returns the search_wikipedia ADK tool.
func NewSearchTool(client *wikivectors.Client, opts ...Option) (tool.Tool, error) {
	return newSingleTool(client, ToolSearchWikipedia, opts...)
}

// NewPagesTool returns the get_wikipedia_pages ADK tool.
func NewPagesTool(client *wikivectors.Client, opts ...Option) (tool.Tool, error) {
	return newSingleTool(client, ToolGetWikipediaPages, opts...)
}

// NewAnswerTool returns the answer_wikipedia_question ADK tool.
func NewAnswerTool(client *wikivectors.Client, opts ...Option) (tool.Tool, error) {
	return newSingleTool(client, ToolAnswerWikipediaQuestion, opts...)
}

// NewChecksTool returns the check_wikipedia_claims ADK tool.
func NewChecksTool(client *wikivectors.Client, opts ...Option) (tool.Tool, error) {
	return newSingleTool(client, ToolCheckWikipediaClaims, opts...)
}

// NewFactsTool returns the get_wikipedia_page_facts ADK tool.
func NewFactsTool(client *wikivectors.Client, opts ...Option) (tool.Tool, error) {
	return newSingleTool(client, ToolGetWikipediaPageFacts, opts...)
}

func newSingleTool(client *wikivectors.Client, name string, opts ...Option) (tool.Tool, error) {
	allOpts := make([]Option, 0, len(opts)+1)
	allOpts = append(allOpts, opts...)
	allOpts = append(allOpts, WithOnly(name))
	list, err := NewTools(client, allOpts...)
	if err != nil {
		return nil, err
	}
	if len(list) != 1 {
		return nil, fmt.Errorf("adk: failed to construct tool %q", name)
	}
	return list[0], nil
}

func buildADKTools(runner *tools.Tools, requireConfirmation bool) ([]tool.Tool, error) {
	geminiTools := runner.Gemini()
	if len(geminiTools) == 0 {
		return []tool.Tool{}, nil
	}
	decls := geminiTools[0].FunctionDeclarations
	out := make([]tool.Tool, 0, len(decls))
	for _, decl := range decls {
		schema, err := mapToJSONSchema(decl.ParametersJsonSchema)
		if err != nil {
			return nil, fmt.Errorf("adk: build schema for %q: %w", decl.Name, err)
		}
		toolName := decl.Name
		t, err := functiontool.New(functiontool.Config{
			Name:                decl.Name,
			Description:         decl.Description,
			InputSchema:         schema,
			RequireConfirmation: requireConfirmation,
		}, func(ctx agent.Context, args map[string]any) (map[string]any, error) {
			return runner.Call(ctx, toolName, args)
		})
		if err != nil {
			return nil, fmt.Errorf("adk: create tool %q: %w", decl.Name, err)
		}
		out = append(out, t)
	}
	return out, nil
}

func mapToJSONSchema(m map[string]any) (*jsonschema.Schema, error) {
	raw, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	var s jsonschema.Schema
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil, err
	}
	return &s, nil
}
