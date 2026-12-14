package langchaingo_test

import (
	"fmt"
	"log"

	wikivectors "github.com/wikivectors/wikivectors-go"
	"github.com/wikivectors/wikivectors-go/langchaingo"
)

func ExampleNewTools() {
	wv, err := wikivectors.New("wv_example_key")
	if err != nil {
		log.Fatal(err)
	}

	tools, err := langchaingo.NewTools(wv, langchaingo.WithLimit(3))
	if err != nil {
		log.Fatal(err)
	}

	for _, t := range tools {
		fmt.Println(t.Name())
	}
	// Output:
	// search_wikipedia
	// get_wikipedia_pages
	// answer_wikipedia_question
	// check_wikipedia_claims
	// get_wikipedia_page_facts
}
