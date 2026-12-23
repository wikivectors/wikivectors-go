// Package wikivectors is the official zero-dependency Go client for the
// WikiVectors API (https://wikivectors.com): current English Wikipedia search,
// cited answers, parallel claim checks, pages, infobox facts, data tables,
// entity disambiguation, similarity search, change feeds, and webhook watches.
//
// Wikipedia text returned by the API is licensed under CC BY-SA 4.0. Keep the
// attribution line (or title and URL) when displaying text.
package wikivectors

import (
	"bytes"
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
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	// Version is the SDK version sent in the User-Agent header.
	Version = "0.5.0"
	// DefaultBaseURL is the production WikiVectors API origin.
	DefaultBaseURL = "https://wikivectors.com"
	// DefaultTimeout is the default per-request timeout.
	DefaultTimeout = 30 * time.Second
	// DefaultMaxRetries is the default retry count for safe retryable failures.
	DefaultMaxRetries = 2

	restartWait  = 2 * time.Second
	maxRetryWait = 10 * time.Second
)

// Client calls the WikiVectors HTTP API with a single API key.
// A Client is safe for concurrent use by multiple goroutines.
type Client struct {
	apiKey     string
	baseURL    string
	httpClient *http.Client
	timeout    time.Duration
	maxRetries int
	sleep      func(context.Context, time.Duration) error

	quotaMu   sync.RWMutex
	lastQuota Quota
}

// Option customizes a Client created by New.
type Option func(*Client)

// WithBaseURL overrides the API origin (default DefaultBaseURL).
func WithBaseURL(baseURL string) Option {
	return func(c *Client) {
		if baseURL != "" {
			c.baseURL = strings.TrimRight(baseURL, "/")
		}
	}
}

// WithHTTPClient sets a custom *http.Client used for requests.
func WithHTTPClient(hc *http.Client) Option {
	return func(c *Client) {
		if hc != nil {
			c.httpClient = hc
		}
	}
}

// WithTimeout sets the default per-call timeout (default 30s).
func WithTimeout(d time.Duration) Option {
	return func(c *Client) {
		if d > 0 {
			c.timeout = d
		}
	}
}

// WithMaxRetries sets how many times safe retryable failures (rate_limited,
// search_unavailable, 502/503 unavailable, cannot_connect with wait <= 10s)
// are retried. Set 0 to disable automatic retries.
func WithMaxRetries(n int) Option {
	return func(c *Client) {
		if n < 0 {
			n = 0
		}
		c.maxRetries = n
	}
}

// WithSleep overrides the backoff sleep function (primarily for tests).
func WithSleep(fn func(context.Context, time.Duration) error) Option {
	return func(c *Client) {
		if fn != nil {
			c.sleep = fn
		}
	}
}

// New creates a WikiVectors API client. If apiKey is empty, New reads
// WIKIVECTORS_KEY (or WIKIVECTORS_API_KEY as an alias) from the environment.
// Surrounding quotes and a leading "Bearer " prefix are trimmed automatically.
func New(apiKey string, opts ...Option) (*Client, error) {
	apiKey = cleanAPIKey(apiKey)
	if apiKey == "" {
		apiKey = cleanAPIKey(os.Getenv("WIKIVECTORS_KEY"))
	}
	if apiKey == "" {
		apiKey = cleanAPIKey(os.Getenv("WIKIVECTORS_API_KEY"))
	}
	if apiKey == "" {
		return nil, errors.New("wikivectors: pass apiKey or set WIKIVECTORS_KEY (or WIKIVECTORS_API_KEY) (get a free key at https://wikivectors.com/account)")
	}
	c := &Client{
		apiKey:     apiKey,
		baseURL:    DefaultBaseURL,
		httpClient: &http.Client{},
		timeout:    DefaultTimeout,
		maxRetries: DefaultMaxRetries,
		sleep:      sleepContext,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(c)
		}
	}
	return c, nil
}

// LastQuota returns the most recent quota and credit headers observed from the API.
func (c *Client) LastQuota() Quota {
	c.quotaMu.RLock()
	defer c.quotaMu.RUnlock()
	return c.lastQuota
}

// Search searches current English Wikipedia by hybrid keyword + semantic meaning (POST /v1/search).
func (c *Client) Search(ctx context.Context, query string, opts *SearchOptions) (*SearchResponse, error) {
	if strings.TrimSpace(query) == "" {
		return nil, errors.New("wikivectors: Search requires a non-empty query")
	}
	body := map[string]any{"query": query}
	if opts != nil {
		if opts.Limit > 0 {
			body["limit"] = opts.Limit
		}
		if opts.MinMatch != nil {
			body["min_match"] = *opts.MinMatch
		}
		if opts.MaxAgeDays > 0 {
			body["max_age_days"] = opts.MaxAgeDays
		}
		if opts.Rerank != nil {
			body["rerank"] = *opts.Rerank
		}
		if opts.OnePerPage {
			body["one_per_page"] = true
		}
		if opts.Deep != nil {
			body["deep"] = *opts.Deep
		}
		if opts.MaxChars > 0 {
			body["max_chars"] = opts.MaxChars
		}
	}
	var out SearchResponse
	if err := c.doJSON(ctx, http.MethodPost, "/v1/search", nil, body, c.timeout, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Answer returns a short, cited answer from current English Wikipedia, or Answered=false (POST /v1/answer).
func (c *Client) Answer(ctx context.Context, query string, opts *AnswerOptions) (*AnswerResponse, error) {
	if strings.TrimSpace(query) == "" {
		return nil, errors.New("wikivectors: Answer requires a non-empty query")
	}
	body := map[string]any{"query": query}
	if opts != nil && len(opts.Options) > 0 {
		body["options"] = opts.Options
	}
	var out AnswerResponse
	if err := c.doJSON(ctx, http.MethodPost, "/v1/answer", nil, body, c.timeout, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Checks answers or fact-checks 1 to 10 typed questions in parallel (POST /v1/answer with checks).
func (c *Client) Checks(ctx context.Context, checks []Check, opts *ChecksOptions) (*ChecksResponse, error) {
	if len(checks) == 0 {
		return nil, errors.New("wikivectors: Checks requires 1 to 10 checks")
	}
	defaultType := CheckType("")
	if opts != nil {
		defaultType = opts.DefaultType
	}
	list := make([]Check, len(checks))
	for i, ch := range checks {
		if ch.Type == "" && defaultType != "" {
			ch.Type = defaultType
		}
		list[i] = ch
	}
	timeout := c.timeout
	if batchTimeout := 60*time.Second + time.Duration(len(list))*6*time.Second; batchTimeout > timeout {
		timeout = batchTimeout
	}
	var out ChecksResponse
	if err := c.doJSON(ctx, http.MethodPost, "/v1/answer", nil, map[string]any{"checks": list}, timeout, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Pages fetches 1 to 20 pages by exact title, Wikidata ID, or page ID (POST /v1/pages).
func (c *Client) Pages(ctx context.Context, req PagesRequest) (*PagesResponse, error) {
	n := 0
	if len(req.Titles) > 0 {
		n++
	}
	if len(req.WikidataIDs) > 0 {
		n++
	}
	if len(req.PageIDs) > 0 {
		n++
	}
	if n != 1 {
		return nil, errors.New("wikivectors: Pages requires exactly one of Titles, WikidataIDs, or PageIDs")
	}
	var out PagesResponse
	if err := c.doJSON(ctx, http.MethodPost, "/v1/pages", nil, req, c.timeout, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Page fetches a single Wikipedia page by title (GET /v1/pages/{title}).
func (c *Client) Page(ctx context.Context, title string, opts *PageOptions) (*Page, error) {
	if strings.TrimSpace(title) == "" {
		return nil, errors.New("wikivectors: Page requires a non-empty title")
	}
	q := url.Values{}
	if opts != nil {
		if opts.Full {
			q.Set("full", "true")
		}
		if opts.AsOf != "" {
			q.Set("as_of", opts.AsOf)
		}
	}
	var out PagesResponse
	if err := c.doJSON(ctx, http.MethodGet, "/v1/pages/"+url.PathEscape(title), q, nil, c.timeout, &out); err != nil {
		return nil, err
	}
	if len(out.Pages) == 0 {
		return &Page{Query: title, Found: false, RequestID: out.RequestID}, nil
	}
	p := out.Pages[0]
	if p.RequestID == "" {
		p.RequestID = out.RequestID
	}
	return &p, nil
}

// Facts returns a page's infobox as structured facts (GET /v1/pages/{title}/facts).
func (c *Client) Facts(ctx context.Context, title string, opts *FactsOptions) (*FactsResponse, error) {
	if strings.TrimSpace(title) == "" {
		return nil, errors.New("wikivectors: Facts requires a non-empty title")
	}
	q := url.Values{}
	if opts != nil && opts.AsOf != "" {
		q.Set("as_of", opts.AsOf)
	}
	var out FactsResponse
	if err := c.doJSON(ctx, http.MethodGet, "/v1/pages/"+url.PathEscape(title)+"/facts", q, nil, c.timeout, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Tables returns a page's parsed wikitables (GET /v1/pages/{title}/tables).
func (c *Client) Tables(ctx context.Context, title string, opts *TablesOptions) (*TablesResponse, error) {
	if strings.TrimSpace(title) == "" {
		return nil, errors.New("wikivectors: Tables requires a non-empty title")
	}
	q := url.Values{}
	if opts != nil && opts.Table > 0 {
		q.Set("table", strconv.Itoa(opts.Table))
	}
	var out TablesResponse
	if err := c.doJSON(ctx, http.MethodGet, "/v1/pages/"+url.PathEscape(title)+"/tables", q, nil, c.timeout, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// TableCSV downloads one Wikipedia table as CSV text with its citation headers
// (GET /v1/pages/{title}/tables?table=N&format=csv). Defaults to table 1.
func (c *Client) TableCSV(ctx context.Context, title string, opts *TablesOptions) (*TableCSVResponse, error) {
	if strings.TrimSpace(title) == "" {
		return nil, errors.New("wikivectors: TableCSV requires a non-empty title")
	}
	table := 1
	if opts != nil && opts.Table > 0 {
		table = opts.Table
	}
	q := url.Values{}
	q.Set("table", strconv.Itoa(table))
	q.Set("format", "csv")

	raw, hdr, err := c.doWithRetry(ctx, http.MethodGet, "/v1/pages/"+url.PathEscape(title)+"/tables", q, nil, c.timeout, "text/csv, application/json")
	if err != nil {
		return nil, err
	}
	return &TableCSVResponse{
		CSV:         string(raw),
		RevisionID:  parseHeaderInt64(hdr.Get("X-Wikipedia-Revision")),
		Permalink:   hdr.Get("X-Wikipedia-Permalink"),
		Attribution: hdr.Get("X-Attribution"),
		RowsTotal:   int(parseHeaderInt64(hdr.Get("X-Rows-Total"))),
		TablesTotal: int(parseHeaderInt64(hdr.Get("X-Tables-Total"))),
	}, nil
}

// Identify disambiguates a name among Wikipedia namesakes (POST /v1/identify).
func (c *Client) Identify(ctx context.Context, name string, opts *IdentifyOptions) (*IdentifyResponse, error) {
	if strings.TrimSpace(name) == "" {
		return nil, errors.New("wikivectors: Identify requires a non-empty name")
	}
	body := map[string]any{"name": name}
	if opts != nil {
		if opts.Hint != "" {
			body["hint"] = opts.Hint
		}
		if opts.Kind != "" {
			body["kind"] = opts.Kind
		}
	}
	var out IdentifyResponse
	if err := c.doJSON(ctx, http.MethodPost, "/v1/identify", nil, body, c.timeout, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Similar finds the Wikipedia pages most similar to a page title or passage ID (POST /v1/similar).
func (c *Client) Similar(ctx context.Context, req SimilarRequest) (*SimilarResponse, error) {
	hasTitle := strings.TrimSpace(req.Title) != ""
	hasPassage := req.PassageID > 0
	if hasTitle == hasPassage {
		return nil, errors.New("wikivectors: Similar requires either Title or PassageID (not both)")
	}
	var out SimilarResponse
	if err := c.doJSON(ctx, http.MethodPost, "/v1/similar", nil, req, c.timeout, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Titles lists Wikipedia article titles matching a prefix or wildcard pattern (GET /v1/titles).
func (c *Client) Titles(ctx context.Context, req TitlesRequest) (*TitlesResponse, error) {
	q := url.Values{}
	if req.Prefix != "" {
		q.Set("prefix", req.Prefix)
	}
	if req.Pattern != "" {
		q.Set("pattern", req.Pattern)
	}
	if req.Sort != "" {
		q.Set("sort", req.Sort)
	}
	if req.Limit > 0 {
		q.Set("limit", strconv.Itoa(req.Limit))
	}
	if req.Offset > 0 {
		q.Set("offset", strconv.Itoa(req.Offset))
	}
	var out TitlesResponse
	if err := c.doJSON(ctx, http.MethodGet, "/v1/titles", q, nil, c.timeout, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Changes polls recent Wikipedia edits applied to the index (GET /v1/changes).
func (c *Client) Changes(ctx context.Context, req ChangesRequest) (*ChangesResponse, error) {
	q := url.Values{}
	if len(req.Pages) > 0 {
		q.Set("pages", strings.Join(req.Pages, "|"))
	}
	if req.Prefix != "" {
		q.Set("prefix", req.Prefix)
	}
	if req.Pattern != "" {
		q.Set("pattern", req.Pattern)
	}
	if req.Since != "" {
		q.Set("since", req.Since)
	}
	if req.After > 0 {
		q.Set("after", strconv.FormatInt(req.After, 10))
	}
	if req.Limit > 0 {
		q.Set("limit", strconv.Itoa(req.Limit))
	}
	var out ChangesResponse
	if err := c.doJSON(ctx, http.MethodGet, "/v1/changes", q, nil, c.timeout, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Watch registers a webhook for a Wikipedia page or title family (POST /v1/watches).
func (c *Client) Watch(ctx context.Context, req WatchRequest) (*WatchResponse, error) {
	if strings.TrimSpace(req.CallbackURL) == "" {
		return nil, errors.New("wikivectors: Watch requires CallbackURL")
	}
	var out WatchResponse
	if err := c.doJSON(ctx, http.MethodPost, "/v1/watches", nil, req, c.timeout, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Watches lists all watches registered on this API key (GET /v1/watches).
func (c *Client) Watches(ctx context.Context) (*WatchesResponse, error) {
	var out WatchesResponse
	if err := c.doJSON(ctx, http.MethodGet, "/v1/watches", nil, nil, c.timeout, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// DeleteWatch deletes a watch by ID (DELETE /v1/watches/{id}).
func (c *Client) DeleteWatch(ctx context.Context, id int64) error {
	_, _, err := c.doWithRetry(ctx, http.MethodDelete, "/v1/watches/"+strconv.FormatInt(id, 10), nil, nil, c.timeout, "application/json")
	return err
}

// VerifyWebhookSignature verifies the X-WikiVectors-Signature header sent on
// page.changed webhook deliveries ("t=<unix>,v1=<hex HMAC-SHA256(secret, '<t>.<body>')>").
// If tolerance > 0, timestamps older or newer than tolerance relative to now are rejected.
func VerifyWebhookSignature(secret, signatureHeader string, body []byte, now time.Time, tolerance time.Duration) error {
	if secret == "" {
		return errors.New("wikivectors: webhook secret is empty")
	}
	var tsStr, sigHex string
	for _, part := range strings.Split(signatureHeader, ",") {
		part = strings.TrimSpace(part)
		if k, v, ok := strings.Cut(part, "="); ok {
			switch k {
			case "t":
				tsStr = v
			case "v1":
				sigHex = v
			}
		}
	}
	if tsStr == "" || sigHex == "" {
		return errors.New("wikivectors: malformed X-WikiVectors-Signature header")
	}
	tsUnix, err := strconv.ParseInt(tsStr, 10, 64)
	if err != nil {
		return errors.New("wikivectors: invalid timestamp in X-WikiVectors-Signature header")
	}
	if tolerance > 0 {
		if now.IsZero() {
			now = time.Now()
		}
		diff := now.Sub(time.Unix(tsUnix, 0))
		if diff < 0 {
			diff = -diff
		}
		if diff > tolerance {
			return fmt.Errorf("wikivectors: webhook signature timestamp outside tolerance (%s)", tolerance)
		}
	}
	gotSig, err := hex.DecodeString(sigHex)
	if err != nil {
		return errors.New("wikivectors: invalid hex signature in X-WikiVectors-Signature header")
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(tsStr))
	mac.Write([]byte("."))
	mac.Write(body)
	if !hmac.Equal(gotSig, mac.Sum(nil)) {
		return errors.New("wikivectors: webhook signature mismatch")
	}
	return nil
}

// RequestKey starts the email-approval device flow (POST /v1/keys/agent), shows
// the verification code via opts.OnCode (or prints it), polls until approved,
// and returns the newly created API key. No existing API key is required.
func RequestKey(ctx context.Context, email, app string, opts *RequestKeyOptions) (string, error) {
	baseURL := DefaultBaseURL
	hc := &http.Client{}
	maxWait := 15 * time.Minute
	sleepFn := sleepContext
	var onCode func(string, string)
	if opts != nil {
		if opts.BaseURL != "" {
			baseURL = strings.TrimRight(opts.BaseURL, "/")
		}
		if opts.HTTPClient != nil {
			hc = opts.HTTPClient
		}
		if opts.MaxWait > 0 {
			maxWait = opts.MaxWait
		}
		if opts.Sleep != nil {
			sleepFn = opts.Sleep
		}
		onCode = opts.OnCode
	}
	c := &Client{
		baseURL:    baseURL,
		httpClient: hc,
		timeout:    DefaultTimeout,
		maxRetries: 0,
		sleep:      sleepFn,
	}
	var start struct {
		Request  string `json:"request"`
		Code     string `json:"code"`
		Interval int    `json:"interval"`
		Message  string `json:"message"`
	}
	if err := c.doJSON(ctx, http.MethodPost, "/v1/keys/agent", nil, map[string]string{
		"email": email,
		"app":   app,
	}, c.timeout, &start); err != nil {
		return "", err
	}
	if onCode != nil {
		onCode(start.Code, start.Message)
	} else if start.Message != "" {
		fmt.Println(start.Message)
	} else {
		fmt.Printf("Check your email and approve code %s.\n", start.Code)
	}
	interval := time.Duration(start.Interval) * time.Second
	if interval <= 0 {
		interval = 5 * time.Second
	}
	pollPath := "/v1/keys/agent/" + url.PathEscape(start.Request)
	var waited time.Duration
	for {
		if err := sleepFn(ctx, interval); err != nil {
			return "", err
		}
		waited += interval
		raw, _, status, err := c.doOnceRaw(ctx, http.MethodGet, pollPath, nil, nil, c.timeout, "application/json")
		if err != nil {
			return "", err
		}
		var poll struct {
			Status  string `json:"status"`
			Key     string `json:"key"`
			Message string `json:"message"`
		}
		_ = json.Unmarshal(raw, &poll)
		if poll.Status == "approved" && poll.Key != "" {
			return poll.Key, nil
		}
		if poll.Status != "pending" {
			code := poll.Status
			if code == "" {
				code = "http_error"
			}
			msg := poll.Message
			if msg == "" {
				msg = "No key was made."
			}
			return "", &Error{Status: status, Code: code, Message: msg}
		}
		if waited >= maxWait {
			return "", &Error{
				Status:  http.StatusRequestTimeout,
				Code:    "timeout",
				Message: fmt.Sprintf("No approval after %s. Ask again with RequestKey.", waited),
			}
		}
	}
}

func (c *Client) doJSON(ctx context.Context, method, path string, query url.Values, body any, timeout time.Duration, out any) error {
	var bodyBytes []byte
	if body != nil {
		var err error
		bodyBytes, err = json.Marshal(body)
		if err != nil {
			return fmt.Errorf("wikivectors: encode request: %w", err)
		}
	}
	raw, _, err := c.doWithRetry(ctx, method, path, query, bodyBytes, timeout, "application/json")
	if err != nil {
		return err
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("wikivectors: decode response: %w", err)
		}
	}
	return nil
}

func (c *Client) doWithRetry(ctx context.Context, method, path string, query url.Values, body []byte, timeout time.Duration, accept string) ([]byte, http.Header, error) {
	for attempt := 0; ; attempt++ {
		raw, hdr, err := c.doOnce(ctx, method, path, query, body, timeout, accept)
		if err == nil {
			return raw, hdr, nil
		}
		var wvErr *Error
		if !errors.As(err, &wvErr) || attempt >= c.maxRetries || !isSafeRetryCode(wvErr.Code) {
			return nil, nil, err
		}
		wait := wvErr.RetryAfter
		if wait <= 0 {
			wait = time.Second
		}
		if wait > maxRetryWait {
			return nil, nil, err
		}
		if sleepErr := c.sleep(ctx, wait); sleepErr != nil {
			return nil, nil, sleepErr
		}
	}
}

func (c *Client) doOnce(ctx context.Context, method, path string, query url.Values, body []byte, timeout time.Duration, accept string) ([]byte, http.Header, error) {
	raw, hdr, status, err := c.doOnceRaw(ctx, method, path, query, body, timeout, accept)
	if err != nil {
		return nil, nil, err
	}
	if status >= 200 && status < 300 {
		return raw, hdr, nil
	}
	return nil, hdr, parseAPIError(status, raw, hdr)
}

func (c *Client) doOnceRaw(ctx context.Context, method, path string, query url.Values, body []byte, timeout time.Duration, accept string) ([]byte, http.Header, int, error) {
	fullURL := c.baseURL + path
	if len(query) > 0 {
		fullURL += "?" + query.Encode()
	}
	reqCtx := ctx
	var cancel context.CancelFunc
	if timeout > 0 {
		reqCtx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	var bodyReader io.Reader
	if body != nil {
		bodyReader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(reqCtx, method, fullURL, bodyReader)
	if err != nil {
		return nil, nil, 0, fmt.Errorf("wikivectors: build request: %w", err)
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("User-Agent", "wikivectors-go/"+Version)
	if c.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, nil, 0, classifyNetError(ctx, req.URL.Host, timeout, err)
	}
	defer resp.Body.Close()
	c.recordQuota(resp.Header)

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, resp.Header, resp.StatusCode, classifyNetError(ctx, req.URL.Host, timeout, err)
	}
	return raw, resp.Header, resp.StatusCode, nil
}

func (c *Client) recordQuota(hdr http.Header) {
	limitStr := hdr.Get("X-RateLimit-Limit")
	remStr := hdr.Get("X-RateLimit-Remaining")
	if limitStr == "" && remStr == "" {
		return
	}
	q := Quota{
		HasQuota:         true,
		Limit:            int(parseHeaderInt64(limitStr)),
		Remaining:        int(parseHeaderInt64(remStr)),
		CreditsRemaining: int(parseHeaderInt64(hdr.Get("X-Credits-Remaining"))),
	}
	if resetUnix := parseHeaderInt64(hdr.Get("X-RateLimit-Reset")); resetUnix > 0 {
		q.Reset = time.Unix(resetUnix, 0).UTC()
	}
	c.quotaMu.Lock()
	c.lastQuota = q
	c.quotaMu.Unlock()
}

func parseAPIError(status int, raw []byte, hdr http.Header) *Error {
	var env struct {
		Error struct {
			Code       string `json:"code"`
			Message    string `json:"message"`
			RequestID  string `json:"request_id"`
			Retryable  bool   `json:"retryable"`
			RetryAfter *int   `json:"retry_after"`
		} `json:"error"`
	}
	_ = json.Unmarshal(raw, &env)
	e := env.Error

	var retryAfter time.Duration
	if e.RetryAfter != nil && *e.RetryAfter > 0 {
		retryAfter = time.Duration(*e.RetryAfter) * time.Second
	} else if sec := parseHeaderInt64(hdr.Get("Retry-After")); sec > 0 {
		retryAfter = time.Duration(sec) * time.Second
	}

	if e.Code == "" && (status == http.StatusBadGateway || status == http.StatusServiceUnavailable) {
		if retryAfter == 0 {
			retryAfter = restartWait
		}
		return &Error{
			Status:     status,
			Code:       "unavailable",
			Message:    fmt.Sprintf("WikiVectors is restarting (%d). Try again in a few seconds.", status),
			Retryable:  true,
			RetryAfter: retryAfter,
		}
	}
	if e.Code == "" && status == http.StatusGatewayTimeout {
		return &Error{
			Status:     status,
			Code:       "timeout",
			Message:    "No reply in time (504). The call may have run; try again if you need it.",
			Retryable:  true,
			RetryAfter: retryAfter,
		}
	}
	code := e.Code
	if code == "" {
		code = "http_error"
	}
	msg := e.Message
	if msg == "" {
		s := strings.TrimSpace(string(raw))
		if len(s) > 200 {
			s = s[:200]
		}
		if s == "" {
			s = http.StatusText(status)
		}
		msg = s
	}
	return &Error{
		Status:     status,
		Code:       code,
		Message:    msg,
		RequestID:  e.RequestID,
		Retryable:  e.Retryable,
		RetryAfter: retryAfter,
	}
}

func classifyNetError(parentCtx context.Context, host string, timeout time.Duration, err error) error {
	if parentCtx.Err() != nil {
		return parentCtx.Err()
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return &Error{
			Status:    0,
			Code:      "timeout",
			Message:   fmt.Sprintf("No reply from %s in %s. The call may have run; try again or raise the timeout.", host, timeout),
			Retryable: true,
			Err:       err,
		}
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return &Error{
			Status:    0,
			Code:      "timeout",
			Message:   fmt.Sprintf("No reply from %s in %s. The call may have run; try again or raise the timeout.", host, timeout),
			Retryable: true,
			Err:       err,
		}
	}
	lower := strings.ToLower(err.Error())
	if errors.Is(err, syscall.ECONNREFUSED) || strings.Contains(lower, "connection refused") || strings.Contains(lower, "actively refused") {
		return &Error{
			Status:     0,
			Code:       "cannot_connect",
			Message:    fmt.Sprintf("Could not connect to %s (refused). Try again in a few seconds.", host),
			Retryable:  true,
			RetryAfter: restartWait,
			Err:        err,
		}
	}
	return &Error{
		Status:    0,
		Code:      "connection_error",
		Message:   fmt.Sprintf("Could not reach %s: %v. Check this machine's internet connection, proxy or firewall, then try again. Status: https://wikivectors.com/health", host, err),
		Retryable: false,
		Err:       err,
	}
}

func isSafeRetryCode(code string) bool {
	switch code {
	case "rate_limited", "search_unavailable", "unavailable", "cannot_connect":
		return true
	default:
		return false
	}
}

func cleanAPIKey(raw string) string {
	s := strings.TrimSpace(raw)
	if len(s) >= 2 && ((s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'')) {
		s = strings.TrimSpace(s[1 : len(s)-1])
	}
	if len(s) >= 7 && strings.EqualFold(s[:7], "bearer ") {
		s = strings.TrimSpace(s[7:])
	}
	return s
}

func parseHeaderInt64(v string) int64 {
	n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
	if err != nil {
		return 0
	}
	return n
}

func sleepContext(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
