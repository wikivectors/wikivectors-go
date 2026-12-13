# wikivectors-go

Official zero-dependency Go client for [WikiVectors](https://wikivectors.com) — fresh English Wikipedia for AI apps.

Search current English Wikipedia by meaning, get short cited answers, fact-check up to 10 claims in parallel, look up pages, infobox facts and data tables, disambiguate names, poll recent edits, and verify page-watch webhooks. Wikipedia edits reach the index within the hour.

- **Zero dependencies** (Go 1.22+ standard library only)
- **Full API coverage** (`Search`, `Answer`, `Checks`, `Pages`, `Page`, `Facts`, `Tables`, `TableCSV`, `Identify`, `Similar`, `Titles`, `Changes`, `Watch`, `Watches`, `DeleteWatch`, `VerifyWebhookSignature`, `RequestKey`)
- **Safe automatic retries** on transient `rate_limited`, `search_unavailable`, `unavailable` (502/503), and `cannot_connect` errors (calls that never ran, so never double-charged)
- **Free tier:** 1,000 searches a month, no card ([get a key](https://wikivectors.com/account)), then $2 per 1,000 prepaid

## Install

```bash
go get github.com/wikivectors/wikivectors-go
```

Set your API key in the environment:

```bash
export WIKIVECTORS_KEY=wv_live_...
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

	// Hybrid keyword + vector search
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

## Errors, retries, and quota

API and transport errors return `*wikivectors.Error` with `Status`, `Code`, `Message`, `RequestID`, `Retryable`, and `RetryAfter`.

By default the client retries safe transient errors (`rate_limited`, `search_unavailable`, 502/503 `unavailable`, `cannot_connect`) up to 2 times when `RetryAfter <= 10s`. Disable retries with `wikivectors.WithMaxRetries(0)`.

Check remaining quota and prepaid credits after any call with `wv.LastQuota()`.

## License

Code is MIT. Wikipedia text returned by the API is licensed under [CC BY-SA 4.0](https://creativecommons.org/licenses/by-sa/4.0/) — keep the `Attribution` line (or title and URL) when displaying text.

Docs: [wikivectors.com/docs](https://wikivectors.com/docs) · Reference: [pkg.go.dev/github.com/wikivectors/wikivectors-go](https://pkg.go.dev/github.com/wikivectors/wikivectors-go)
