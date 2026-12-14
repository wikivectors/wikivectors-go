package adk_test

import (
	"fmt"

	wikivectors "github.com/wikivectors/wikivectors-go"
	wvadk "github.com/wikivectors/wikivectors-go/adk"
)

func ExampleNewToolset() {
	wv, err := wikivectors.New("wv_example_key")
	if err != nil {
		panic(err)
	}
	ts, err := wvadk.NewToolset(wv, wvadk.WithLimit(3))
	if err != nil {
		panic(err)
	}
	fmt.Println(ts.Name(), ts.Names())
	// Output:
	// wikivectors [search_wikipedia get_wikipedia_pages answer_wikipedia_question check_wikipedia_claims get_wikipedia_page_facts]
}
