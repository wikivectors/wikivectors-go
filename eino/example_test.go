package eino_test

import (
	"context"
	"fmt"

	"github.com/cloudwego/eino/components/retriever"
	"github.com/cloudwego/eino/compose"
	wikivectors "github.com/wikivectors/wikivectors-go"
	wveino "github.com/wikivectors/wikivectors-go/eino"
)

func ExampleNewRetriever() {
	wv, err := wikivectors.New("") // reads WIKIVECTORS_KEY
	if err != nil {
		panic(err)
	}
	ret, err := wveino.NewRetriever(wv, wveino.WithTopK(5))
	if err != nil {
		panic(err)
	}
	docs, err := ret.Retrieve(context.Background(), "Who won the 2026 FIFA World Cup?", retriever.WithTopK(3))
	if err != nil {
		panic(err)
	}
	for _, d := range docs {
		fmt.Println(d.MetaData["title"], d.MetaData["permalink"])
	}
}

func ExampleNewTools() {
	wv, err := wikivectors.New("") // reads WIKIVECTORS_KEY
	if err != nil {
		panic(err)
	}
	agentTools, err := wveino.NewTools(wv, wveino.WithLimit(3))
	if err != nil {
		panic(err)
	}
	_ = compose.ToolsNodeConfig{Tools: agentTools}
	fmt.Println(len(agentTools))
}
