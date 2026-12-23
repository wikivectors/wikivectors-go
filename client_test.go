package wikivectors_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	wikivectors "github.com/wikivectors/wikivectors-go"
)

func noSleep(_ context.Context, _ time.Duration) error { return nil }

func newTestServer(t *testing.T, h http.HandlerFunc) (*httptest.Server, *wikivectors.Client) {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	c, err := wikivectors.New("wv_live_testkey",
		wikivectors.WithBaseURL(srv.URL),
		wikivectors.WithSleep(noSleep),
	)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return srv, c
}

func TestNewKeyHandling(t *testing.T) {
	t.Setenv("WIKIVECTORS_KEY", "")
	t.Setenv("WIKIVECTORS_API_KEY", "")
	if _, err := wikivectors.New(""); err == nil {
		t.Fatal("expected error when no key is provided or in env")
	}

	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"results":[],"mode":"hybrid","request_id":"req_1"}`))
	}))
	defer srv.Close()

	t.Setenv("WIKIVECTORS_KEY", `  "Bearer wv_live_from_env"  `)
	c, err := wikivectors.New("", wikivectors.WithBaseURL(srv.URL))
	if err != nil {
		t.Fatalf("New from env: %v", err)
	}
	if _, err := c.Search(context.Background(), "aurora", nil); err != nil {
		t.Fatalf("Search: %v", err)
	}
	if gotAuth != "Bearer wv_live_from_env" {
		t.Fatalf("Authorization = %q, want %q", gotAuth, "Bearer wv_live_from_env")
	}

	// Fallback to WIKIVECTORS_API_KEY when WIKIVECTORS_KEY is empty.
	t.Setenv("WIKIVECTORS_KEY", "")
	t.Setenv("WIKIVECTORS_API_KEY", ` 'Bearer wv_live_alias' `)
	c, err = wikivectors.New("", wikivectors.WithBaseURL(srv.URL))
	if err != nil {
		t.Fatalf("New from WIKIVECTORS_API_KEY: %v", err)
	}
	if _, err := c.Search(context.Background(), "aurora", nil); err != nil {
		t.Fatalf("Search alias: %v", err)
	}
	if gotAuth != "Bearer wv_live_alias" {
		t.Fatalf("Authorization alias = %q, want %q", gotAuth, "Bearer wv_live_alias")
	}

	// WIKIVECTORS_KEY takes precedence over WIKIVECTORS_API_KEY.
	t.Setenv("WIKIVECTORS_KEY", "wv_live_primary")
	c, err = wikivectors.New("", wikivectors.WithBaseURL(srv.URL))
	if err != nil {
		t.Fatalf("New precedence: %v", err)
	}
	if _, err := c.Search(context.Background(), "aurora", nil); err != nil {
		t.Fatalf("Search primary: %v", err)
	}
	if gotAuth != "Bearer wv_live_primary" {
		t.Fatalf("Authorization primary = %q, want %q", gotAuth, "Bearer wv_live_primary")
	}

	// Explicit apiKey takes precedence over both env vars.
	c, err = wikivectors.New("wv_live_explicit", wikivectors.WithBaseURL(srv.URL))
	if err != nil {
		t.Fatalf("New explicit: %v", err)
	}
	if _, err := c.Search(context.Background(), "aurora", nil); err != nil {
		t.Fatalf("Search explicit: %v", err)
	}
	if gotAuth != "Bearer wv_live_explicit" {
		t.Fatalf("Authorization explicit = %q, want %q", gotAuth, "Bearer wv_live_explicit")
	}
}

func TestSearchAndQuotaHeaders(t *testing.T) {
	var gotMethod, gotPath, gotUA string
	var gotBody map[string]any
	_, c := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotPath, gotUA = r.Method, r.URL.Path, r.Header.Get("User-Agent")
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("X-RateLimit-Limit", "1000")
		w.Header().Set("X-RateLimit-Remaining", "995")
		w.Header().Set("X-RateLimit-Reset", "1798761600")
		w.Header().Set("X-Credits-Remaining", "5000")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"results": [{
				"passage_id": 42,
				"page_id": 100,
				"title": "Aurora",
				"section": "",
				"text": "An aurora is a natural light display.",
				"url": "https://en.wikipedia.org/wiki/Aurora",
				"permalink": "https://en.wikipedia.org/w/index.php?oldid=1382287719",
				"revision_id": 1382287719,
				"license": "CC BY-SA 4.0",
				"attribution": "Wikipedia contributors, \"Aurora\", CC BY-SA 4.0",
				"score": 0.91,
				"match": 0.87,
				"exact_title_match": false,
				"description": "Atmospheric effect",
				"wikidata_id": "Q40609",
				"revised_at": "2026-12-01T10:00:00Z",
				"flags": ["citation needed"]
			}],
			"mode": "hybrid",
			"index_synced_at": "2026-12-13T12:00:00Z",
			"request_id": "req_abc"
		}`))
	})

	minMatch := 0.5
	res, err := c.Search(context.Background(), "what causes the northern lights", &wikivectors.SearchOptions{
		Limit:      3,
		MinMatch:   &minMatch,
		MaxAgeDays: 365,
	})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if gotMethod != http.MethodPost || gotPath != "/v1/search" {
		t.Fatalf("got %s %s, want POST /v1/search", gotMethod, gotPath)
	}
	if !strings.HasPrefix(gotUA, "wikivectors-go/") {
		t.Fatalf("User-Agent = %q, want wikivectors-go/...", gotUA)
	}
	if gotBody["query"] != "what causes the northern lights" || gotBody["limit"] != float64(3) || gotBody["min_match"] != 0.5 || gotBody["max_age_days"] != float64(365) {
		t.Fatalf("unexpected request body: %#v", gotBody)
	}
	if _, has := gotBody["rerank"]; has {
		t.Fatalf("rerank should be omitted when nil: %#v", gotBody)
	}
	if _, has := gotBody["one_per_page"]; has {
		t.Fatalf("one_per_page should be omitted when false: %#v", gotBody)
	}
	if len(res.Results) != 1 || res.Results[0].Title != "Aurora" || res.Results[0].RevisionID != 1382287719 {
		t.Fatalf("unexpected results: %#v", res.Results)
	}
	if res.Results[0].Match == nil || *res.Results[0].Match != 0.87 {
		t.Fatalf("Match = %v, want 0.87", res.Results[0].Match)
	}
	if res.Mode != "hybrid" || res.RequestID != "req_abc" {
		t.Fatalf("unexpected metadata: %#v", res)
	}
	q := c.LastQuota()
	if !q.HasQuota || q.Limit != 1000 || q.Remaining != 995 || q.CreditsRemaining != 5000 || q.Reset.Unix() != 1798761600 {
		t.Fatalf("unexpected quota: %#v", q)
	}
}

func TestSearchRerankAndOnePerPage(t *testing.T) {
	var gotBody map[string]any
	_, c := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"results":[],"mode":"hybrid","request_id":"req_opt"}`))
	})

	rerank := false
	if _, err := c.Search(context.Background(), "capital of Australia", &wikivectors.SearchOptions{
		Limit:      5,
		Rerank:     &rerank,
		OnePerPage: true,
	}); err != nil {
		t.Fatalf("Search: %v", err)
	}
	if gotBody["rerank"] != false {
		t.Fatalf("rerank = %#v, want false", gotBody["rerank"])
	}
	if gotBody["one_per_page"] != true {
		t.Fatalf("one_per_page = %#v, want true", gotBody["one_per_page"])
	}
}

func TestSearchDeepAndMaxChars(t *testing.T) {
	var gotBody map[string]any
	_, c := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"results":[],"mode":"hybrid","request_id":"req_opt"}`))
	})

	deep := false
	if _, err := c.Search(context.Background(), "capital of Australia", &wikivectors.SearchOptions{
		Limit:    5,
		Deep:     &deep,
		MaxChars: 1200,
	}); err != nil {
		t.Fatalf("Search: %v", err)
	}
	if gotBody["deep"] != false {
		t.Fatalf("deep = %#v, want false", gotBody["deep"])
	}
	if gotBody["max_chars"] != float64(1200) {
		t.Fatalf("max_chars = %#v, want 1200", gotBody["max_chars"])
	}
}

func TestAnswerAndChecks(t *testing.T) {
	t.Run("answer", func(t *testing.T) {
		var gotBody map[string]any
		_, c := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewDecoder(r.Body).Decode(&gotBody)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"answer": "Over 30,000 ft",
				"detail": "Mount Everest is 29,031.7 ft, wait no [1].",
				"answered": true,
				"choice": "Over 30,000 ft",
				"no_answer_reason": null,
				"sources": [{"ref": 1, "passage_id": 7, "page_id": 8, "title": "Mount Everest", "section": "", "text": "...", "url": "https://en.wikipedia.org/wiki/Mount_Everest", "permalink": "https://en.wikipedia.org/w/index.php?oldid=1", "revision_id": 1, "license": "CC BY-SA 4.0", "attribution": "attr", "score": 0.9}],
				"model": "openai/gpt-oss-120b",
				"searches_charged": 5,
				"mode": "hybrid",
				"request_id": "req_ans"
			}`))
		})
		res, err := c.Answer(context.Background(), "Is Everest over 30,000 ft?", &wikivectors.AnswerOptions{
			Options: []string{"Over 30,000 ft", "Under 30,000 ft"},
		})
		if err != nil {
			t.Fatalf("Answer: %v", err)
		}
		if !res.Answered || res.Answer == nil || *res.Answer != "Over 30,000 ft" || res.SearchesCharged != 5 || len(res.Sources) != 1 || res.Sources[0].Ref != 1 {
			t.Fatalf("unexpected answer: %#v", res)
		}
		if _, ok := gotBody["options"]; !ok {
			t.Fatalf("expected options in body: %#v", gotBody)
		}
	})

	t.Run("checks", func(t *testing.T) {
		var gotBody struct {
			Checks []wikivectors.Check `json:"checks"`
		}
		_, c := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewDecoder(r.Body).Decode(&gotBody)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"checks": [
					{"name":"alive","question":"Is Ada Lovelace alive?","type":"yes_no","answered":true,"value":false,"answer":"No","detail":"She died in 1852 [1].","no_answer_reason":null,"sources":[]},
					{"name":"born","question":"What year was Ada Lovelace born?","type":"number","answered":true,"value":1815,"answer":"1815","detail":"Born 1815 [1].","no_answer_reason":null,"sources":[]}
				],
				"answered": 2,
				"searches_charged": 10,
				"mode": "hybrid",
				"request_id": "req_chk"
			}`))
		})
		res, err := c.Checks(context.Background(), []wikivectors.Check{
			{Name: "alive", Question: "Is Ada Lovelace alive?"},
			{Name: "born", Question: "What year was Ada Lovelace born?", Type: wikivectors.CheckNumber},
		}, &wikivectors.ChecksOptions{DefaultType: wikivectors.CheckYesNo})
		if err != nil {
			t.Fatalf("Checks: %v", err)
		}
		if len(gotBody.Checks) != 2 || gotBody.Checks[0].Type != wikivectors.CheckYesNo || gotBody.Checks[1].Type != wikivectors.CheckNumber {
			t.Fatalf("default type not applied properly: %#v", gotBody.Checks)
		}
		if res.Answered != 2 || res.SearchesCharged != 10 {
			t.Fatalf("unexpected checks response: %#v", res)
		}
		if b, ok := res.Checks[0].BoolValue(); !ok || b {
			t.Fatalf("BoolValue = (%v, %v), want (false, true)", b, ok)
		}
		if n, ok := res.Checks[1].FloatValue(); !ok || n != 1815 {
			t.Fatalf("FloatValue = (%v, %v), want (1815, true)", n, ok)
		}
	})
}

func TestPagesAndSinglePage(t *testing.T) {
	t.Run("batch", func(t *testing.T) {
		var gotBody map[string]any
		_, c := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost || r.URL.Path != "/v1/pages" {
				t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			}
			_ = json.NewDecoder(r.Body).Decode(&gotBody)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"pages": [
					{"query":"JFK","found":true,"page_id":5119376,"title":"John F. Kennedy","redirected_from":"JFK","is_person":true,"disambiguation":false,"text":"John Fitzgerald Kennedy...","url":"https://en.wikipedia.org/wiki/John_F._Kennedy","permalink":"https://en.wikipedia.org/w/index.php?oldid=9","revision_id":9,"license":"CC BY-SA 4.0","sections":["","Early life"],"passages":[{"passage_id":1,"section":"","text":"Lead"}]},
					{"query":"Elon Muskk","found":false,"did_you_mean":["Elon Musk"],"reason":"No exact match"}
				],
				"request_id": "req_pg"
			}`))
		})
		res, err := c.Pages(context.Background(), wikivectors.PagesRequest{
			Titles: []string{"JFK", "Elon Muskk"},
			Full:   true,
			AsOf:   "2020-06-01",
		})
		if err != nil {
			t.Fatalf("Pages: %v", err)
		}
		if gotBody["full"] != true || gotBody["as_of"] != "2020-06-01" {
			t.Fatalf("unexpected body: %#v", gotBody)
		}
		if len(res.Pages) != 2 || !res.Pages[0].Found || res.Pages[0].Title != "John F. Kennedy" || len(res.Pages[0].Passages) != 1 {
			t.Fatalf("unexpected pages[0]: %#v", res.Pages)
		}
		if res.Pages[1].Found || len(res.Pages[1].DidYouMean) != 1 || res.Pages[1].DidYouMean[0] != "Elon Musk" {
			t.Fatalf("unexpected pages[1]: %#v", res.Pages[1])
		}
	})

	t.Run("single GET", func(t *testing.T) {
		var gotURL string
		_, c := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
			gotURL = r.URL.RequestURI()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"pages":[{"query":"Ada Lovelace","found":true,"page_id":974,"title":"Ada Lovelace","text":"Augusta Ada King..."}],"request_id":"req_1"}`))
		})
		p, err := c.Page(context.Background(), "Ada Lovelace", &wikivectors.PageOptions{Full: true, AsOf: "2020-06-01"})
		if err != nil {
			t.Fatalf("Page: %v", err)
		}
		if !strings.HasPrefix(gotURL, "/v1/pages/Ada%20Lovelace?") || !strings.Contains(gotURL, "full=true") || !strings.Contains(gotURL, "as_of=2020-06-01") {
			t.Fatalf("got URL %q", gotURL)
		}
		if !p.Found || p.Title != "Ada Lovelace" || p.RequestID != "req_1" {
			t.Fatalf("unexpected page: %#v", p)
		}
	})
}

func TestFactsTablesAndCSV(t *testing.T) {
	t.Run("facts", func(t *testing.T) {
		var gotURI string
		_, c := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
			gotURI = r.URL.RequestURI()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"query":"AC/DC","found":true,"page_id":1,"title":"AC/DC","status":"ok",
				"infobox":{"type":"band","name":"AC/DC","facts":[{"label":"Origin","value":"Sydney, Australia","date":"1973"}]},
				"url":"https://en.wikipedia.org/wiki/AC/DC","revision_id":77,"license":"CC BY-SA 4.0","request_id":"req_f"
			}`))
		})
		res, err := c.Facts(context.Background(), "AC/DC", &wikivectors.FactsOptions{AsOf: "2020-06-01"})
		if err != nil {
			t.Fatalf("Facts: %v", err)
		}
		if gotURI != "/v1/pages/AC%2FDC/facts?as_of=2020-06-01" {
			t.Fatalf("got URI %q", gotURI)
		}
		if res.Infobox == nil || len(res.Infobox.Facts) != 1 || res.Infobox.Facts[0].Label != "Origin" {
			t.Fatalf("unexpected facts: %#v", res)
		}
	})

	t.Run("tables", func(t *testing.T) {
		var gotURI string
		_, c := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
			gotURI = r.URL.RequestURI()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"query":"Tokyo","found":true,"page_id":2,"title":"Tokyo","status":"ok","table":2,"tables_total":5,
				"tables":[{"section":"Climate","columns":["Month","Avg"],"rows":[["Jan","5.2"]],"rows_total":12}],
				"url":"https://en.wikipedia.org/wiki/Tokyo","revision_id":88,"license":"CC BY-SA 4.0","request_id":"req_t"
			}`))
		})
		res, err := c.Tables(context.Background(), "Tokyo", &wikivectors.TablesOptions{Table: 2})
		if err != nil {
			t.Fatalf("Tables: %v", err)
		}
		if gotURI != "/v1/pages/Tokyo/tables?table=2" {
			t.Fatalf("got URI %q", gotURI)
		}
		if res.TablesTotal != 5 || len(res.Tables) != 1 || res.Tables[0].Columns[0] != "Month" {
			t.Fatalf("unexpected tables: %#v", res)
		}
	})

	t.Run("table csv", func(t *testing.T) {
		var gotURI, gotAccept string
		_, c := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
			gotURI = r.URL.RequestURI()
			gotAccept = r.Header.Get("Accept")
			w.Header().Set("Content-Type", "text/csv; charset=utf-8")
			w.Header().Set("X-Wikipedia-Revision", "12345")
			w.Header().Set("X-Wikipedia-Permalink", "https://en.wikipedia.org/w/index.php?oldid=12345")
			w.Header().Set("X-Attribution", "Wikipedia contributors, CC BY-SA 4.0")
			w.Header().Set("X-Rows-Total", "12")
			w.Header().Set("X-Tables-Total", "4")
			_, _ = w.Write([]byte("Month,Avg\nJan,5.2\n"))
		})
		res, err := c.TableCSV(context.Background(), "Tokyo", nil)
		if err != nil {
			t.Fatalf("TableCSV: %v", err)
		}
		if gotURI != "/v1/pages/Tokyo/tables?format=csv&table=1" {
			t.Fatalf("got URI %q", gotURI)
		}
		if !strings.Contains(gotAccept, "text/csv") {
			t.Fatalf("Accept = %q, want text/csv", gotAccept)
		}
		if res.CSV != "Month,Avg\nJan,5.2\n" || res.RevisionID != 12345 || res.RowsTotal != 12 || res.TablesTotal != 4 || res.Permalink == "" {
			t.Fatalf("unexpected csv response: %#v", res)
		}
	})
}

func TestIdentifySimilarTitlesChangesWatches(t *testing.T) {
	t.Run("identify", func(t *testing.T) {
		_, c := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"query":{"name":"Michael Jordan","hint":"professor","kind":"person"},"match":{"page_id":1,"title":"Michael I. Jordan","score":0.95,"why":["hint match"],"is_person":true},"sure":true,"candidates":[],"request_id":"req_id"}`))
		})
		res, err := c.Identify(context.Background(), "Michael Jordan", &wikivectors.IdentifyOptions{Hint: "professor", Kind: "person"})
		if err != nil {
			t.Fatalf("Identify: %v", err)
		}
		if !res.Sure || res.Match == nil || res.Match.Title != "Michael I. Jordan" {
			t.Fatalf("unexpected identify: %#v", res)
		}
	})

	t.Run("similar", func(t *testing.T) {
		var gotBody map[string]any
		_, c := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewDecoder(r.Body).Decode(&gotBody)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"source":{"page_id":1,"title":"Ada Lovelace","url":"https://en.wikipedia.org/wiki/Ada_Lovelace"},"results":[{"title":"Charles Babbage","score":0.85}],"request_id":"req_sim"}`))
		})
		res, err := c.Similar(context.Background(), wikivectors.SimilarRequest{Title: "Ada Lovelace", Limit: 5})
		if err != nil {
			t.Fatalf("Similar: %v", err)
		}
		if gotBody["title"] != "Ada Lovelace" || gotBody["limit"] != float64(5) {
			t.Fatalf("unexpected body: %#v", gotBody)
		}
		if res.Source.Title != "Ada Lovelace" || len(res.Results) != 1 {
			t.Fatalf("unexpected similar: %#v", res)
		}
		if _, err := c.Similar(context.Background(), wikivectors.SimilarRequest{}); err == nil {
			t.Fatal("expected validation error when neither title nor passage_id is set")
		}
	})

	t.Run("titles", func(t *testing.T) {
		var gotURI string
		_, c := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
			gotURI = r.URL.RequestURI()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"titles":[{"page_id":1,"title":"2026 in science"}],"more":true,"next_offset":10,"query":{"prefix":"2026 in ","sort":"newest","limit":10,"offset":0},"request_id":"req_tit"}`))
		})
		res, err := c.Titles(context.Background(), wikivectors.TitlesRequest{Prefix: "2026 in ", Sort: "newest", Limit: 10})
		if err != nil {
			t.Fatalf("Titles: %v", err)
		}
		if !strings.HasPrefix(gotURI, "/v1/titles?") || !strings.Contains(gotURI, "sort=newest") || !strings.Contains(gotURI, "limit=10") {
			t.Fatalf("unexpected URI: %q", gotURI)
		}
		if !res.More || res.NextOffset != 10 || len(res.Titles) != 1 {
			t.Fatalf("unexpected titles: %#v", res)
		}
	})

	t.Run("changes", func(t *testing.T) {
		var gotPages string
		_, c := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
			gotPages = r.URL.Query().Get("pages")
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"changes":[{"change_id":55,"page_id":1,"title":"Ada Lovelace","kind":"edited","recorded_at":"2026-12-13T10:00:00Z","url":"https://en.wikipedia.org/wiki/Ada_Lovelace","diff_url":"https://en.wikipedia.org/w/index.php?diff=2&oldid=1"}],"next_after":55,"request_id":"req_ch"}`))
		})
		res, err := c.Changes(context.Background(), wikivectors.ChangesRequest{
			Pages: []string{"Ada Lovelace", "Telephone"},
			Limit: 25,
		})
		if err != nil {
			t.Fatalf("Changes: %v", err)
		}
		if gotPages != "Ada Lovelace|Telephone" {
			t.Fatalf("pages param = %q, want Ada Lovelace|Telephone", gotPages)
		}
		if res.NextAfter != 55 || len(res.Changes) != 1 || res.Changes[0].Kind != "edited" {
			t.Fatalf("unexpected changes: %#v", res)
		}
	})

	t.Run("watches CRUD", func(t *testing.T) {
		_, c := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodPost && r.URL.Path == "/v1/watches":
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusCreated)
				_, _ = w.Write([]byte(`{"watch":{"id":7,"page_id":1,"title":"Aurora","callback_url":"https://example.com/hook","secret":"whsec_123","status":"active","created_at":"2026-12-13T10:00:00Z"},"request_id":"req_w1"}`))
			case r.Method == http.MethodGet && r.URL.Path == "/v1/watches":
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"watches":[{"id":7,"title":"Aurora","callback_url":"https://example.com/hook","status":"active","created_at":"2026-12-13T10:00:00Z"}],"request_id":"req_w2"}`))
			case r.Method == http.MethodDelete && r.URL.Path == "/v1/watches/7":
				w.WriteHeader(http.StatusNoContent)
			default:
				http.NotFound(w, r)
			}
		})
		created, err := c.Watch(context.Background(), wikivectors.WatchRequest{Page: "Aurora", CallbackURL: "https://example.com/hook"})
		if err != nil || created.Watch.ID != 7 || created.Watch.Secret != "whsec_123" {
			t.Fatalf("Watch: %#v, %v", created, err)
		}
		listed, err := c.Watches(context.Background())
		if err != nil || len(listed.Watches) != 1 || listed.Watches[0].ID != 7 {
			t.Fatalf("Watches: %#v, %v", listed, err)
		}
		if err := c.DeleteWatch(context.Background(), 7); err != nil {
			t.Fatalf("DeleteWatch: %v", err)
		}
	})
}

func TestRetriesAndErrors(t *testing.T) {
	t.Run("retries rate_limited and 502 then succeeds", func(t *testing.T) {
		var calls atomic.Int32
		var waited []time.Duration
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n := calls.Add(1)
			// Verify body is sent on every retry.
			b, _ := io.ReadAll(r.Body)
			if !strings.Contains(string(b), "aurora") {
				t.Errorf("attempt %d missing body: %q", n, string(b))
			}
			switch n {
			case 1:
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("Retry-After", "1")
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = w.Write([]byte(`{"error":{"code":"rate_limited","message":"Slow down","request_id":"r1","retryable":true,"retry_after":1}}`))
			case 2:
				w.WriteHeader(http.StatusBadGateway)
				_, _ = w.Write([]byte("<html>502 Bad Gateway</html>"))
			default:
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"results":[],"mode":"hybrid","request_id":"r3"}`))
			}
		}))
		defer srv.Close()

		c, err := wikivectors.New("wv_live_test",
			wikivectors.WithBaseURL(srv.URL),
			wikivectors.WithSleep(func(_ context.Context, d time.Duration) error {
				waited = append(waited, d)
				return nil
			}),
		)
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		res, err := c.Search(context.Background(), "aurora", nil)
		if err != nil {
			t.Fatalf("Search: %v", err)
		}
		if res.RequestID != "r3" || calls.Load() != 3 || len(waited) != 2 {
			t.Fatalf("calls=%d waited=%v res=%#v", calls.Load(), waited, res)
		}
		if waited[0] != time.Second || waited[1] != 2*time.Second {
			t.Fatalf("waited = %v, want [1s 2s]", waited)
		}
	})

	t.Run("does not retry non-retryable or long retry_after", func(t *testing.T) {
		var calls atomic.Int32
		_, c := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"code":"invalid_api_key","message":"Bad key","request_id":"r_auth","retryable":false}}`))
		})
		_, err := c.Search(context.Background(), "aurora", nil)
		var wvErr *wikivectors.Error
		if !errors.As(err, &wvErr) {
			t.Fatalf("expected *wikivectors.Error, got %T: %v", err, err)
		}
		if wvErr.Status != 401 || wvErr.Code != "invalid_api_key" || wvErr.Retryable || calls.Load() != 1 {
			t.Fatalf("unexpected error/calls: %#v calls=%d", wvErr, calls.Load())
		}
	})

	t.Run("does not retry when retry_after exceeds 10s", func(t *testing.T) {
		var calls atomic.Int32
		_, c := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":{"code":"rate_limited","message":"Slow down","request_id":"r_rl","retryable":true,"retry_after":30}}`))
		})
		_, err := c.Search(context.Background(), "aurora", nil)
		var wvErr *wikivectors.Error
		if !errors.As(err, &wvErr) {
			t.Fatalf("expected *wikivectors.Error, got %T: %v", err, err)
		}
		if wvErr.RetryAfter != 30*time.Second || calls.Load() != 1 {
			t.Fatalf("unexpected retry_after=%v calls=%d", wvErr.RetryAfter, calls.Load())
		}
	})

	t.Run("timeout returns code timeout without retry", func(t *testing.T) {
		var calls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			time.Sleep(150 * time.Millisecond)
			w.WriteHeader(http.StatusOK)
		}))
		defer srv.Close()

		c, err := wikivectors.New("wv_live_test",
			wikivectors.WithBaseURL(srv.URL),
			wikivectors.WithTimeout(30*time.Millisecond),
			wikivectors.WithSleep(noSleep),
		)
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		_, err = c.Search(context.Background(), "aurora", nil)
		var wvErr *wikivectors.Error
		if !errors.As(err, &wvErr) {
			t.Fatalf("expected *wikivectors.Error, got %T: %v", err, err)
		}
		if wvErr.Status != 0 || wvErr.Code != "timeout" || calls.Load() != 1 {
			t.Fatalf("unexpected timeout error: %#v calls=%d", wvErr, calls.Load())
		}
	})

	t.Run("connection refused returns cannot_connect", func(t *testing.T) {
		// Open and immediately close a local listener to get a guaranteed refused port.
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("Listen: %v", err)
		}
		addr := ln.Addr().String()
		_ = ln.Close()

		c, err := wikivectors.New("wv_live_test",
			wikivectors.WithBaseURL("http://"+addr),
			wikivectors.WithMaxRetries(0),
		)
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		_, err = c.Search(context.Background(), "aurora", nil)
		var wvErr *wikivectors.Error
		if !errors.As(err, &wvErr) {
			t.Fatalf("expected *wikivectors.Error, got %T: %v", err, err)
		}
		if wvErr.Status != 0 || wvErr.Code != "cannot_connect" || !wvErr.Retryable {
			t.Fatalf("unexpected error: %#v", wvErr)
		}
	})
}

func TestVerifyWebhookSignature(t *testing.T) {
	secret := "whsec_supersecret"
	body := []byte(`{"type":"page.changed","watch_id":7}`)
	now := time.Unix(1797160000, 0)

	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(fmt.Sprintf("%d.", now.Unix())))
	mac.Write(body)
	sig := fmt.Sprintf("t=%d,v1=%s", now.Unix(), hex.EncodeToString(mac.Sum(nil)))

	if err := wikivectors.VerifyWebhookSignature(secret, sig, body, now.Add(30*time.Second), 5*time.Minute); err != nil {
		t.Fatalf("valid signature rejected: %v", err)
	}
	if err := wikivectors.VerifyWebhookSignature(secret, sig, []byte(`{"tampered":true}`), now, 5*time.Minute); err == nil {
		t.Fatal("tampered body should fail")
	}
	if err := wikivectors.VerifyWebhookSignature("wrong", sig, body, now, 5*time.Minute); err == nil {
		t.Fatal("wrong secret should fail")
	}
	if err := wikivectors.VerifyWebhookSignature(secret, sig, body, now.Add(10*time.Minute), 5*time.Minute); err == nil {
		t.Fatal("expired timestamp should fail")
	}
	if err := wikivectors.VerifyWebhookSignature(secret, sig, body, now.Add(10*time.Minute), 0); err != nil {
		t.Fatalf("tolerance=0 should ignore age: %v", err)
	}
}

func TestRequestKey(t *testing.T) {
	var polls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost && r.URL.Path == "/v1/keys/agent" {
			_, _ = w.Write([]byte(`{"request":"req_tok","code":"KXQ7-M3PD","interval":1,"message":"Approve KXQ7-M3PD"}`))
			return
		}
		if r.Method == http.MethodGet && r.URL.Path == "/v1/keys/agent/req_tok" {
			if polls.Add(1) == 1 {
				w.WriteHeader(http.StatusAccepted)
				_, _ = w.Write([]byte(`{"status":"pending"}`))
				return
			}
			_, _ = w.Write([]byte(`{"status":"approved","key":"wv_live_approved_key"}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	var seenCode string
	key, err := wikivectors.RequestKey(context.Background(), "dev@example.com", "My Go App", &wikivectors.RequestKeyOptions{
		BaseURL: srv.URL,
		OnCode:  func(code, _ string) { seenCode = code },
		Sleep:   noSleep,
	})
	if err != nil {
		t.Fatalf("RequestKey: %v", err)
	}
	if seenCode != "KXQ7-M3PD" || key != "wv_live_approved_key" {
		t.Fatalf("seenCode=%q key=%q", seenCode, key)
	}
}
