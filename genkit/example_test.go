package genkit_test

import (
	"context"
	"fmt"

	"github.com/firebase/genkit/go/ai"
	"github.com/firebase/genkit/go/genkit"
	wikivectors "github.com/wikivectors/wikivectors-go"
	wvgenkit "github.com/wikivectors/wikivectors-go/genkit"
)

func ExamplePlugin() {
	ctx := context.Background()

	// Initialize Genkit with the WikiVectors plugin (reads WIKIVECTORS_KEY).
	g := genkit.Init(ctx, genkit.WithPlugins(&wvgenkit.Plugin{
		K:     5,
		Limit: 5,
	}))

	// Retrieve current English Wikipedia paragraphs with citations.
	resp, err := genkit.Retrieve(ctx, g,
		ai.WithRetriever(wvgenkit.RetrieverRef(nil)),
		ai.WithTextDocs("Who won the 2026 FIFA World Cup?"),
		ai.WithConfig(&wvgenkit.RetrieverConfig{K: 3}),
	)
	if err != nil {
		return
	}
	for _, doc := range resp.Documents {
		fmt.Println(doc.Metadata["title"], doc.Metadata["url"])
	}
}

func ExampleNewTools() {
	wv, err := wikivectors.New("") // reads WIKIVECTORS_KEY
	if err != nil {
		return
	}

	// Pass standalone tool actions directly to genkit.Generate via ai.WithTools.
	agentTools, err := wvgenkit.NewTools(wv, wvgenkit.WithLimit(3))
	if err != nil {
		return
	}
	fmt.Println(len(agentTools))
}
