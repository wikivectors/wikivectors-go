package tools_test

import (
	"fmt"

	wikivectors "github.com/wikivectors/wikivectors-go"
	"github.com/wikivectors/wikivectors-go/tools"
)

func ExampleNew() {
	wv, err := wikivectors.New("wv_example_key")
	if err != nil {
		panic(err)
	}
	tl, err := tools.New(wv, tools.WithLimit(3))
	if err != nil {
		panic(err)
	}
	fmt.Println("OpenAI Chat tools:", len(tl.OpenAIChat()))
	fmt.Println("OpenAI Responses tools:", len(tl.OpenAIResponses()))
	fmt.Println("Anthropic tools:", len(tl.Anthropic()))
	fmt.Println("Gemini declarations:", len(tl.Gemini()[0].FunctionDeclarations))
	// Output:
	// OpenAI Chat tools: 5
	// OpenAI Responses tools: 5
	// Anthropic tools: 5
	// Gemini declarations: 5
}
