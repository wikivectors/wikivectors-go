package wikivectors_test

import (
	"context"
	"fmt"
	"log"

	wikivectors "github.com/wikivectors/wikivectors-go"
)

func ExampleClient_Search() {
	wv, err := wikivectors.New("") // reads WIKIVECTORS_KEY
	if err != nil {
		log.Fatal(err)
	}
	res, err := wv.Search(context.Background(), "what causes the northern lights", &wikivectors.SearchOptions{
		Limit: 3,
	})
	if err != nil {
		log.Fatal(err)
	}
	for _, p := range res.Results {
		fmt.Println(p.Title, p.Permalink)
	}
}

func ExampleClient_Checks() {
	wv, err := wikivectors.New("") // reads WIKIVECTORS_KEY
	if err != nil {
		log.Fatal(err)
	}
	res, err := wv.Checks(context.Background(), []wikivectors.Check{
		{Name: "alive", Question: "Is Ada Lovelace alive?", Type: wikivectors.CheckYesNo},
		{Name: "born", Question: "In what year was Ada Lovelace born?", Type: wikivectors.CheckNumber},
	}, nil)
	if err != nil {
		log.Fatal(err)
	}
	for _, c := range res.Checks {
		fmt.Printf("%s: %v\n", c.Name, c.Value)
	}
}
