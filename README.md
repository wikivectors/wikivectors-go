# wikivectors-go

Official zero-dependency Go client for [WikiVectors](https://wikivectors.com) — fresh English Wikipedia for AI apps.

Search current English Wikipedia by meaning, get short cited answers, fact-check up to 10 claims in parallel, look up pages, infobox facts and data tables, disambiguate names, poll recent edits, and verify page-watch webhooks. Wikipedia edits reach the index within the hour.

- **Zero dependencies** (Go 1.22+ standard library only)
- **Full API coverage** (`Search`, `Answer`, `Checks`, `Pages`, `Page`, `Facts`, `Tables`, `TableCSV`, `Identify`, `Similar`, `Titles`, `Changes`, `Watch`, `Watches`, `DeleteWatch`, `VerifyWebhookSignature`, `RequestKey`)
- **Built-in agent tools** (`github.com/wikivectors/wikivectors-go/tools`) for OpenAI Chat Completions, OpenAI Responses, Anthropic Messages, and Google Gemini, zero-dependency **LangChainGo** tools (`github.com/wikivectors/wikivectors-go/langchaingo`), and separate Go submodules for **Google ADK for Go** (`github.com/wikivectors/wikivectors-go/adk`), **CloudWeGo Eino** (`github.com/wikivectors/wikivectors-go/eino`), and **Firebase Genkit for Go** (`github.com/wikivectors/wikivectors-go/genkit`)
- **Safe automatic retries** on transient `rate_limited`, `search_unavailable`, `unavailable` (502/503), and `cannot_connect` errors (calls that never ran, so never double-charged)
- **Free tier:** 1,000 searches a month, no card ([get a key](https://wikivectors.com/account)), then $1 per 1,000 prepaid

## Install

```bash
go get github.com/wikivectors/wikivectors-go
```

Set your API key in the environment:

```bash
export WIKIVECTORS_KEY=wv_live_...  # WIKIVECTORS_API_KEY is also accepted
```

## Quick start

```go
package main

import (
	"context"
	"fmt"
	"log"

	wikivectors "github.com/wikivectors/wikivectors-go"
)

func main() {
	wv, err := wikivectors.New("") // reads WIKIVECTORS_KEY
	if err != nil {
		log.Fatal(err)
	}

	ctx := context.Background()

	// Hybrid keyword + vector search (optional SearchOptions: Limit, MinMatch, MaxAgeDays, Rerank, OnePerPage, Deep, MaxChars)
	res, err := wv.Search(ctx, "who won the 2026 FIFA World Cup", &wikivectors.SearchOptions{Limit: 3})
	if err != nil {
		log.Fatal(err)
	}
	for _, p := range res.Results {
		fmt.Printf("%s — %s\n%s\n\n", p.Title, p.Permalink, p.Text)
	}
}
```

## Cited answers and batch fact-checks

```go
// Single cited answer
ans, err := wv.Answer(ctx, "When was Ada Lovelace born?", nil)
if err != nil {
	log.Fatal(err)
}
if ans.Answered && ans.Answer != nil {
	fmt.Println(*ans.Answer)
}

// Up to 10 typed checks in one parallel call
batch, err := wv.Checks(ctx, []wikivectors.Check{
	{Name: "alive", Question: "Is Ada Lovelace alive?", Type: wikivectors.CheckYesNo},
	{Name: "born", Question: "In what year was Ada Lovelace born?", Type: wikivectors.CheckNumber},
}, nil)
if err != nil {
	log.Fatal(err)
}
for _, c := range batch.Checks {
	fmt.Printf("%s: answered=%v value=%v\n", c.Name, c.Answered, c.Value)
}
```

## Pages, infobox facts, and tables

```go
// Batch lookup (up to 20 titles; follows redirects)
pages, err := wv.Pages(ctx, wikivectors.PagesRequest{
	Titles: []string{"Ada Lovelace", "JFK"},
})

// Single page (optional Full: true and AsOf: "2020-06-01")
page, err := wv.Page(ctx, "Ada Lovelace", &wikivectors.PageOptions{Full: true})

// Structured infobox facts
facts, err := wv.Facts(ctx, "Tokyo", nil)

// Parsed data tables, or one table directly as CSV with citation headers
tables, err := wv.Tables(ctx, "List of tallest buildings", &wikivectors.TablesOptions{Table: 1})
csvTable, err := wv.TableCSV(ctx, "Tokyo", &wikivectors.TablesOptions{Table: 2})
```

## Disambiguation, similarity, titles, changes, and webhooks

```go
// Disambiguate a name
id, err := wv.Identify(ctx, "Michael Jordan", &wikivectors.IdentifyOptions{
	Hint: "professor, machine learning",
	Kind: "person",
})

// Find similar pages
sim, err := wv.Similar(ctx, wikivectors.SimilarRequest{Title: "Ada Lovelace", Limit: 5})

// List titles by prefix or pattern
titles, err := wv.Titles(ctx, wikivectors.TitlesRequest{Prefix: "2026 in ", Sort: "newest", Limit: 20})

// Poll recent edits
ch, err := wv.Changes(ctx, wikivectors.ChangesRequest{Pages: []string{"Ada Lovelace", "Telephone"}})

// Register a webhook watch and verify incoming deliveries
watch, err := wv.Watch(ctx, wikivectors.WatchRequest{
	Page:        "Ada Lovelace",
	CallbackURL: "https://example.com/wikivectors-hook",
})
// Inside your HTTP webhook handler:
err = wikivectors.VerifyWebhookSignature(watch.Watch.Secret, r.Header.Get("X-WikiVectors-Signature"), rawBody, time.Now(), 5*time.Minute)
```

## Agent tools (OpenAI, Anthropic, and Google Gemini)

`github.com/wikivectors/wikivectors-go/tools` (v0.2.0+, zero extra dependencies) gives your LLM agent five ready Wikipedia tools (`search_wikipedia`, `get_wikipedia_pages`, `answer_wikipedia_question`, `check_wikipedia_claims`, `get_wikipedia_page_facts`) plus `Call` and `CallJSON` runners:

```go
import (
	wikivectors "github.com/wikivectors/wikivectors-go"
	"github.com/wikivectors/wikivectors-go/tools"
)

wv, err := wikivectors.New("") // reads WIKIVECTORS_KEY
tl, err := tools.New(wv, tools.WithLimit(3)) // optional tools.WithOnly("search_wikipedia", ...)

// OpenAI Chat Completions (also OpenRouter, Groq, Ollama, LM Studio):
//   req.Tools = tl.OpenAIChat()
//   content, err := tl.CallJSON(ctx, toolCall.Function.Name, toolCall.Function.Arguments)
//
// OpenAI Responses API:
//   req.Tools = tl.OpenAIResponses()
//
// Anthropic Messages API:
//   req.Tools = tl.Anthropic()
//   content, err := tl.CallJSON(ctx, block.Name, block.Input)
//
// Google Gemini (google.golang.org/genai or Gemini REST API):
//   req.Tools = tl.Gemini()
//   result, err := tl.Call(ctx, fnCall.Name, fnCall.Args)
```

Runnable single-file Go agent example (OpenAI, Ollama, Groq, OpenRouter, Anthropic, or Gemini): [go-tool-calling-agent](https://github.com/wikivectors/examples/tree/main/go-tool-calling-agent).

## LangChainGo agent tools

`github.com/wikivectors/wikivectors-go/langchaingo` (v0.3.0+, zero extra dependencies) provides all five WikiVectors agent tools implementing `github.com/tmc/langchaingo/tools.Tool` (`Name`, `Description`, `Call`). Each tool accepts plain text or JSON input, so it works out of the box with both `OpenAIFunctionsAgent` and `OneShotAgent` (ReAct):

```go
import (
	"github.com/tmc/langchaingo/agents"
	"github.com/tmc/langchaingo/chains"
	"github.com/tmc/langchaingo/llms/openai"
	lctools "github.com/tmc/langchaingo/tools"
	wikivectors "github.com/wikivectors/wikivectors-go"
	wvlc "github.com/wikivectors/wikivectors-go/langchaingo"
)

wv, err := wikivectors.New("") // reads WIKIVECTORS_KEY
agentTools, err := wvlc.NewToolsFor[lctools.Tool](wv, wvlc.WithLimit(3))

llm, err := openai.New()
agent := agents.NewOpenAIFunctionsAgent(llm, agentTools)
executor := agents.NewExecutor(agent)
answer, err := chains.Run(ctx, executor, "Who won the 2026 FIFA World Cup?")
```

Runnable LangChainGo example (OpenAI, Ollama, Groq, OpenRouter): [go-langchaingo-agent](https://github.com/wikivectors/examples/tree/main/go-langchaingo-agent).

## Google ADK for Go tools and toolset

`github.com/wikivectors/wikivectors-go/adk` (`adk/v0.1.0+`, separate Go submodule so the core client stays zero-dependency on Go 1.22+) provides a Google ADK `tool.Toolset` and all five Wikipedia `tool.Tool` functions for [`google.golang.org/adk/v2`](https://github.com/google/adk-go):

```bash
go get github.com/wikivectors/wikivectors-go/adk
```

```go
import (
	wikivectors "github.com/wikivectors/wikivectors-go"
	wvadk "github.com/wikivectors/wikivectors-go/adk"
	"google.golang.org/adk/v2/agent/llmagent"
	"google.golang.org/adk/v2/model/gemini"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/genai"
)

wv, err := wikivectors.New("") // reads WIKIVECTORS_KEY
ts, err := wvadk.NewToolset(wv, wvadk.WithLimit(3))
llm, err := gemini.NewModel(ctx, "gemini-2.5-flash", &genai.ClientConfig{APIKey: geminiKey})
agent, err := llmagent.New(llmagent.Config{
	Name:     "wiki_researcher",
	Model:    llm,
	Toolsets: []tool.Toolset{ts},
})
```

You can also pass individual tools (`wvadk.NewTools`, `wvadk.NewSearchTool`, `wvadk.NewPagesTool`, `wvadk.NewAnswerTool`, `wvadk.NewChecksTool`, `wvadk.NewFactsTool`), filter with `wvadk.WithOnly(...)`, or enable ADK human-in-the-loop approval with `wvadk.WithRequireConfirmation(true)`.

Runnable Google ADK for Go example (Gemini natively, or OpenAI, Ollama, Groq, OpenRouter via `openaimodel`): [go-google-adk-agent](https://github.com/wikivectors/examples/tree/main/go-google-adk-agent).

## CloudWeGo Eino retriever and agent tools

`github.com/wikivectors/wikivectors-go/eino` (`eino/v0.1.0+`, separate Go submodule on Go 1.22+ so the core client stays zero-dependency) provides both a CloudWeGo Eino `retriever.Retriever` and all five Wikipedia `tool.InvokableTool` functions for [`github.com/cloudwego/eino`](https://github.com/cloudwego/eino):

```bash
go get github.com/wikivectors/wikivectors-go/eino
```

```go
import (
	"github.com/cloudwego/eino/components/retriever"
	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/eino/flow/agent/react"
	wikivectors "github.com/wikivectors/wikivectors-go"
	wveino "github.com/wikivectors/wikivectors-go/eino"
)

wv, err := wikivectors.New("") // reads WIKIVECTORS_KEY

// RAG Retriever (works standalone or inside compose.Graph via AddRetrieverNode):
ret, err := wveino.NewRetriever(wv, wveino.WithTopK(5))
docs, err := ret.Retrieve(ctx, "Who won the 2026 FIFA World Cup?", retriever.WithTopK(3))

// Five Wikipedia agent tools for compose.ToolsNode and react.NewAgent:
agentTools, err := wveino.NewTools(wv, wveino.WithLimit(3))
ag, err := react.NewAgent(ctx, &react.AgentConfig{
	ToolCallingModel: chatModel,
	ToolsConfig:      compose.ToolsNodeConfig{Tools: agentTools},
})
```

You can also use `wveino.NewInvokableTools`, single constructors (`wveino.NewSearchTool`, `wveino.NewPagesTool`, `wveino.NewAnswerTool`, `wveino.NewChecksTool`, `wveino.NewFactsTool`), `wveino.WithOnly(...)`, or retriever filters (`wveino.WithMinMatch`, `wveino.WithMaxAgeDays`, `wveino.WithScoreThreshold`, and call-time `retriever.WithTopK` / `retriever.WithScoreThreshold`).

Runnable CloudWeGo Eino example (ReAct agent with OpenAI, Ollama, Groq, or OpenRouter, plus `--retrieve` RAG mode with no LLM needed): [go-eino-agent](https://github.com/wikivectors/examples/tree/main/go-eino-agent).

## Firebase Genkit for Go plugin, retriever, and agent tools

`github.com/wikivectors/wikivectors-go/genkit` (`genkit/v0.1.0+`, separate Go submodule on Go 1.25+ so the core client stays zero-dependency) provides a Firebase Genkit `api.Plugin`, a `wikivectors/wikipedia` `ai.RetrieverAction`, and all five Wikipedia agent tools for [`github.com/firebase/genkit/go`](https://github.com/firebase/genkit):

```bash
go get github.com/wikivectors/wikivectors-go/genkit
```

```go
import (
	"github.com/firebase/genkit/go/ai"
	"github.com/firebase/genkit/go/genkit"
	wvgenkit "github.com/wikivectors/wikivectors-go/genkit"
)

// Register the wikivectors/wikipedia retriever and all five Wikipedia agent tools:
g := genkit.Init(ctx, genkit.WithPlugins(
	&wvgenkit.Plugin{K: 5, Limit: 5}, // reads WIKIVECTORS_KEY
))

// Retrieve current English Wikipedia paragraphs with citations:
retResp, err := genkit.Retrieve(ctx, g,
	ai.WithRetriever(wvgenkit.RetrieverRef(nil)),
	ai.WithTextDocs("Who won the 2026 FIFA World Cup?"),
	ai.WithConfig(&wvgenkit.RetrieverConfig{K: 3}),
)

// Or let any Genkit model call all five Wikipedia agent tools:
resp, err := genkit.Generate(ctx, g,
	ai.WithModel(model),
	ai.WithPrompt("Who won the 2026 FIFA World Cup?"),
	ai.WithTools(wvgenkit.ToolRefs()...),
)
```

You can also pass standalone tools directly without the plugin (`wvgenkit.NewTools`, `wvgenkit.NewToolActions`, or single constructors `wvgenkit.NewSearchTool`, `wvgenkit.NewPagesTool`, `wvgenkit.NewAnswerTool`, `wvgenkit.NewChecksTool`, `wvgenkit.NewFactsTool`), register on an existing Genkit instance (`wvgenkit.DefineRetriever`, `wvgenkit.DefineTools`), or filter tools with `wvgenkit.WithOnly(...)`.

Runnable Firebase Genkit for Go example (Google Gemini, OpenAI, Ollama, Groq, or OpenRouter, plus `--retrieve` RAG mode with no LLM needed): [go-genkit-agent](https://github.com/wikivectors/examples/tree/main/go-genkit-agent).

## Errors, retries, and quota

API and transport errors return `*wikivectors.Error` with `Status`, `Code`, `Message`, `RequestID`, `Retryable`, and `RetryAfter`.

By default the client retries safe transient errors (`rate_limited`, `search_unavailable`, 502/503 `unavailable`, `cannot_connect`) up to 2 times when `RetryAfter <= 10s`. Disable retries with `wikivectors.WithMaxRetries(0)`.

Check remaining quota and prepaid credits after any call with `wv.LastQuota()`.

## License

Code is MIT. Wikipedia text returned by the API is licensed under [CC BY-SA 4.0](https://creativecommons.org/licenses/by-sa/4.0/) — keep the `Attribution` line (or title and URL) when displaying text.

Docs: [wikivectors.com/docs](https://wikivectors.com/docs) · Reference: [pkg.go.dev/github.com/wikivectors/wikivectors-go](https://pkg.go.dev/github.com/wikivectors/wikivectors-go)
