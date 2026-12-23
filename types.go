package wikivectors

import (
	"context"
	"fmt"
	"net/http"
	"time"
)

// Error is returned when the WikiVectors API replies with an error status or
// when no reply arrives (Status == 0).
type Error struct {
	// Status is the HTTP status code, or 0 when no reply arrived
	// (codes "cannot_connect", "timeout", "connection_error").
	Status int
	// Code is the machine-readable error code from the API or client.
	Code string
	// Message is the human-readable error message.
	Message string
	// RequestID is the server request identifier, if present.
	RequestID string
	// Retryable is true when the same call may succeed later.
	Retryable bool
	// RetryAfter is the suggested wait before retrying, when set.
	RetryAfter time.Duration
	// Err is the underlying transport error, if any.
	Err error
}

// Error implements the error interface.
func (e *Error) Error() string {
	if e.RequestID != "" {
		return fmt.Sprintf("wikivectors: %d %s: %s (request %s)", e.Status, e.Code, e.Message, e.RequestID)
	}
	return fmt.Sprintf("wikivectors: %d %s: %s", e.Status, e.Code, e.Message)
}

// Unwrap returns the underlying transport error, if any.
func (e *Error) Unwrap() error { return e.Err }

// Quota holds the latest rate-limit and prepaid credit headers returned by the API.
type Quota struct {
	// HasQuota is true once the client has observed quota headers on a response.
	HasQuota bool
	// Limit is the monthly free search allowance (X-RateLimit-Limit).
	Limit int
	// Remaining is the remaining free searches this month (X-RateLimit-Remaining).
	Remaining int
	// Reset is when the monthly free allowance resets (X-RateLimit-Reset).
	Reset time.Time
	// CreditsRemaining is prepaid searches remaining (X-Credits-Remaining).
	CreditsRemaining int
}

// Passage is one ranked Wikipedia paragraph with its link, exact revision, and license.
// Wikipedia text is CC BY-SA 4.0: display Attribution or Title + URL when showing text.
type Passage struct {
	PassageID       int64      `json:"passage_id"`
	PageID          int64      `json:"page_id"`
	Title           string     `json:"title"`
	Section         string     `json:"section"`
	Text            string     `json:"text"`
	URL             string     `json:"url"`
	Permalink       string     `json:"permalink"`
	RevisionID      int64      `json:"revision_id"`
	License         string     `json:"license"`
	Attribution     string     `json:"attribution"`
	Score           float64    `json:"score"`
	Match           *float64   `json:"match,omitempty"`
	ExactTitleMatch bool       `json:"exact_title_match,omitempty"`
	Description     *string    `json:"description,omitempty"`
	WikidataID      *string    `json:"wikidata_id,omitempty"`
	RevisedAt       *time.Time `json:"revised_at,omitempty"`
	TextChangedAt   *time.Time `json:"text_changed_at,omitempty"`
	Flags           []string   `json:"flags,omitempty"`
}

// SearchOptions configures POST /v1/search.
type SearchOptions struct {
	// Limit is the number of paragraphs to return (1-20, default 5).
	Limit int
	// MinMatch drops results scoring below this threshold (0-1).
	MinMatch *float64
	// MaxAgeDays keeps only results from pages edited in the last N days (1-36500).
	MaxAgeDays int
	// Rerank controls neural reranking (nil/true runs reranking; false returns hybrid results faster with Match=nil).
	Rerank *bool
	// OnePerPage keeps only the highest-ranked passage per Wikipedia page (up to Limit distinct pages).
	OnePerPage bool
	// Deep controls the deep full-page prose scan and full global extras FTS (nil/true enabled; false for fast mode).
	Deep *bool
	// MaxChars optionally caps total passage text returned across results (200-50000 Unicode characters).
	MaxChars int
}

// SearchResponse is returned by Client.Search.
type SearchResponse struct {
	Results       []Passage  `json:"results"`
	Mode          string     `json:"mode"`
	IndexSyncedAt *time.Time `json:"index_synced_at"`
	Note          string     `json:"note,omitempty"`
	RequestID     string     `json:"request_id"`
}

// AnswerOptions configures POST /v1/answer for a single question.
type AnswerOptions struct {
	// Options constrains the answer to one of 2-10 exact choices (or "None of these").
	Options []string
}

// AnswerSource is a cited passage referenced by [Ref] in an answer's Detail.
type AnswerSource struct {
	Ref int `json:"ref"`
	Passage
}

// AnswerResponse is returned by Client.Answer.
type AnswerResponse struct {
	Answer          *string        `json:"answer"`
	Detail          *string        `json:"detail"`
	Answered        bool           `json:"answered"`
	Choice          *string        `json:"choice,omitempty"`
	NoAnswerReason  *string        `json:"no_answer_reason"`
	Sources         []AnswerSource `json:"sources"`
	Model           string         `json:"model,omitempty"`
	SearchesCharged int            `json:"searches_charged"`
	Mode            string         `json:"mode"`
	IndexSyncedAt   *time.Time     `json:"index_synced_at"`
	RequestID       string         `json:"request_id"`
}

// CheckType sets the expected typed value for a batch check.
type CheckType string

const (
	CheckYesNo  CheckType = "yes_no"
	CheckChoice CheckType = "choice"
	CheckNumber CheckType = "number"
	CheckText   CheckType = "text"
)

// Check is one typed question in a parallel batch Checks call (1-10 per request).
type Check struct {
	Name     string    `json:"name,omitempty"`
	Question string    `json:"question"`
	Type     CheckType `json:"type,omitempty"`
	Options  []string  `json:"options,omitempty"`
}

// ChecksOptions configures Client.Checks.
type ChecksOptions struct {
	// DefaultType is applied to any Check whose Type is empty.
	DefaultType CheckType
}

// CheckResult is one check's typed result from Client.Checks.
type CheckResult struct {
	Name           string         `json:"name"`
	Question       string         `json:"question"`
	Type           CheckType      `json:"type"`
	Answered       bool           `json:"answered"`
	Value          any            `json:"value"`
	Answer         *string        `json:"answer"`
	Detail         *string        `json:"detail"`
	NoAnswerReason *string        `json:"no_answer_reason"`
	Sources        []AnswerSource `json:"sources"`
}

// BoolValue returns Value as a bool when the check answered with a boolean (e.g. yes_no).
func (r CheckResult) BoolValue() (bool, bool) {
	v, ok := r.Value.(bool)
	return v, ok
}

// FloatValue returns Value as a float64 when the check answered with a number.
func (r CheckResult) FloatValue() (float64, bool) {
	v, ok := r.Value.(float64)
	return v, ok
}

// StringValue returns Value as a string when the check answered with a string (choice or text).
func (r CheckResult) StringValue() (string, bool) {
	v, ok := r.Value.(string)
	return v, ok
}

// ChecksResponse is returned by Client.Checks.
type ChecksResponse struct {
	Checks          []CheckResult `json:"checks"`
	Answered        int           `json:"answered"`
	Model           string        `json:"model,omitempty"`
	SearchesCharged int           `json:"searches_charged"`
	Mode            string        `json:"mode"`
	IndexSyncedAt   *time.Time    `json:"index_synced_at"`
	RequestID       string        `json:"request_id"`
}

// PagesRequest configures POST /v1/pages. Provide exactly one of Titles, WikidataIDs, or PageIDs.
type PagesRequest struct {
	Titles      []string `json:"titles,omitempty"`
	WikidataIDs []string `json:"wikidata_ids,omitempty"`
	PageIDs     []int64  `json:"page_ids,omitempty"`
	Full        bool     `json:"full,omitempty"`
	AsOf        string   `json:"as_of,omitempty"`
}

// PageOptions configures GET /v1/pages/{title}.
type PageOptions struct {
	Full bool
	AsOf string
}

// PagePassage is one paragraph in a full page response.
type PagePassage struct {
	PassageID int64    `json:"passage_id,omitempty"`
	Section   string   `json:"section"`
	Text      string   `json:"text"`
	Flags     []string `json:"flags,omitempty"`
}

// Page is one page lookup result.
type Page struct {
	Query          string        `json:"query"`
	Found          bool          `json:"found"`
	PageID         int64         `json:"page_id,omitempty"`
	Title          string        `json:"title,omitempty"`
	RedirectedFrom string        `json:"redirected_from,omitempty"`
	Description    string        `json:"description,omitempty"`
	WikidataID     string        `json:"wikidata_id,omitempty"`
	Disambiguation *bool         `json:"disambiguation,omitempty"`
	IsPerson       *bool         `json:"is_person,omitempty"`
	Section        string        `json:"section,omitempty"`
	Text           string        `json:"text,omitempty"`
	URL            string        `json:"url,omitempty"`
	Permalink      string        `json:"permalink,omitempty"`
	RevisionID     int64         `json:"revision_id,omitempty"`
	RevisedAt      *time.Time    `json:"revised_at,omitempty"`
	License        string        `json:"license,omitempty"`
	Attribution    string        `json:"attribution,omitempty"`
	Sections       []string      `json:"sections,omitempty"`
	Passages       []PagePassage `json:"passages,omitempty"`
	AsOf           *time.Time    `json:"as_of,omitempty"`
	Reason         string        `json:"reason,omitempty"`
	Note           string        `json:"note,omitempty"`
	DidYouMean     []string      `json:"did_you_mean,omitempty"`
	RequestID      string        `json:"request_id,omitempty"`
}

// PagesResponse is returned by Client.Pages.
type PagesResponse struct {
	Pages         []Page     `json:"pages"`
	IndexSyncedAt *time.Time `json:"index_synced_at"`
	RequestID     string     `json:"request_id"`
}

// FactsOptions configures GET /v1/pages/{title}/facts.
type FactsOptions struct {
	AsOf string
}

// Infobox is a Wikipedia page's structured fact box.
type Infobox struct {
	Type  string `json:"type,omitempty"`
	Name  string `json:"name,omitempty"`
	Facts []Fact `json:"facts"`
}

// Fact is one row inside an Infobox.
type Fact struct {
	Section string   `json:"section,omitempty"`
	Label   string   `json:"label"`
	Value   string   `json:"value"`
	Items   []string `json:"items,omitempty"`
	Links   []Link   `json:"links,omitempty"`
	Date    string   `json:"date,omitempty"`
	Column  int      `json:"column,omitempty"`
}

// Link is a link to another Wikipedia article inside a Fact value.
type Link struct {
	Text  string `json:"text"`
	Title string `json:"title"`
}

// FactsResponse is returned by Client.Facts.
type FactsResponse struct {
	Query          string     `json:"query"`
	Found          bool       `json:"found"`
	PageID         int64      `json:"page_id"`
	Title          string     `json:"title"`
	RedirectedFrom string     `json:"redirected_from,omitempty"`
	Description    string     `json:"description,omitempty"`
	WikidataID     string     `json:"wikidata_id,omitempty"`
	Status         string     `json:"status"`
	Infobox        *Infobox   `json:"infobox"`
	URL            string     `json:"url"`
	Permalink      string     `json:"permalink,omitempty"`
	RevisionID     int64      `json:"revision_id,omitempty"`
	License        string     `json:"license"`
	Attribution    string     `json:"attribution,omitempty"`
	AsOf           *time.Time `json:"as_of,omitempty"`
	RevisedAt      *time.Time `json:"revised_at,omitempty"`
	Reason         string     `json:"reason,omitempty"`
	RequestID      string     `json:"request_id"`
}

// TablesOptions configures GET /v1/pages/{title}/tables and Client.TableCSV.
type TablesOptions struct {
	// Table selects one table (1-based). Leave 0 to fetch all tables (Tables) or table 1 (TableCSV).
	Table int
}

// Table is one parsed Wikipedia data table.
type Table struct {
	Section   string     `json:"section,omitempty"`
	Caption   string     `json:"caption,omitempty"`
	Columns   []string   `json:"columns"`
	Rows      [][]string `json:"rows"`
	RowsTotal int        `json:"rows_total"`
	Notes     []string   `json:"notes,omitempty"`
}

// TablesResponse is returned by Client.Tables.
type TablesResponse struct {
	Query          string  `json:"query"`
	Found          bool    `json:"found"`
	PageID         int64   `json:"page_id"`
	Title          string  `json:"title"`
	RedirectedFrom string  `json:"redirected_from,omitempty"`
	Description    string  `json:"description,omitempty"`
	WikidataID     string  `json:"wikidata_id,omitempty"`
	Status         string  `json:"status"`
	Tables         []Table `json:"tables"`
	Table          int     `json:"table,omitempty"`
	TablesTotal    int     `json:"tables_total"`
	URL            string  `json:"url"`
	Permalink      string  `json:"permalink,omitempty"`
	RevisionID     int64   `json:"revision_id,omitempty"`
	License        string  `json:"license"`
	Attribution    string  `json:"attribution,omitempty"`
	RequestID      string  `json:"request_id"`
}

// TableCSVResponse is returned by Client.TableCSV.
type TableCSVResponse struct {
	CSV         string
	RevisionID  int64
	Permalink   string
	Attribution string
	RowsTotal   int
	TablesTotal int
}

// IdentifyOptions configures POST /v1/identify.
type IdentifyOptions struct {
	Hint string
	Kind string // "person" or "organization"
}

// IdentifyQuery echoes the normalized identify inputs.
type IdentifyQuery struct {
	Name string `json:"name"`
	Hint string `json:"hint,omitempty"`
	Kind string `json:"kind,omitempty"`
}

// IdentifyHit is a candidate Wikipedia article for a name.
type IdentifyHit struct {
	PageID         int64    `json:"page_id"`
	Title          string   `json:"title"`
	RedirectedFrom string   `json:"redirected_from,omitempty"`
	Description    string   `json:"description,omitempty"`
	WikidataID     string   `json:"wikidata_id,omitempty"`
	IsPerson       bool     `json:"is_person"`
	Score          float64  `json:"score"`
	Why            []string `json:"why"`
	Text           string   `json:"text"`
	URL            string   `json:"url"`
	Permalink      string   `json:"permalink"`
	RevisionID     int64    `json:"revision_id"`
	License        string   `json:"license"`
	Attribution    string   `json:"attribution"`
}

// IdentifyResponse is returned by Client.Identify.
type IdentifyResponse struct {
	Query      IdentifyQuery `json:"query"`
	Match      *IdentifyHit  `json:"match"`
	Sure       bool          `json:"sure"`
	Candidates []IdentifyHit `json:"candidates"`
	RequestID  string        `json:"request_id"`
}

// SimilarRequest configures POST /v1/similar. Set either Title or PassageID.
type SimilarRequest struct {
	Title     string `json:"title,omitempty"`
	PassageID int64  `json:"passage_id,omitempty"`
	Limit     int    `json:"limit,omitempty"`
}

// SimilarSource identifies the source page or passage for a similarity lookup.
type SimilarSource struct {
	PageID         int64  `json:"page_id"`
	Title          string `json:"title"`
	RedirectedFrom string `json:"redirected_from,omitempty"`
	PassageID      int64  `json:"passage_id,omitempty"`
	URL            string `json:"url"`
}

// SimilarResponse is returned by Client.Similar.
type SimilarResponse struct {
	Source        SimilarSource `json:"source"`
	Results       []Passage     `json:"results"`
	IndexSyncedAt *time.Time    `json:"index_synced_at"`
	RequestID     string        `json:"request_id"`
}

// TitlesRequest configures GET /v1/titles. Set either Prefix or Pattern.
type TitlesRequest struct {
	Prefix  string
	Pattern string
	Sort    string // "popular", "newest", or "title"
	Limit   int
	Offset  int
}

// TitlesQuery echoes the parsed title query.
type TitlesQuery struct {
	Prefix  string `json:"prefix,omitempty"`
	Pattern string `json:"pattern,omitempty"`
	Sort    string `json:"sort"`
	Limit   int    `json:"limit"`
	Offset  int    `json:"offset"`
}

// TitleHit is one article in a title search.
type TitleHit struct {
	PageID         int64      `json:"page_id"`
	Title          string     `json:"title"`
	Description    string     `json:"description,omitempty"`
	URL            string     `json:"url"`
	RevisionID     int64      `json:"revision_id"`
	RevisedAt      *time.Time `json:"revised_at"`
	Disambiguation bool       `json:"disambiguation"`
	IsPerson       bool       `json:"is_person"`
}

// TitlesResponse is returned by Client.Titles.
type TitlesResponse struct {
	Titles     []TitleHit  `json:"titles"`
	More       bool        `json:"more"`
	NextOffset int         `json:"next_offset,omitempty"`
	Query      TitlesQuery `json:"query"`
	RequestID  string      `json:"request_id"`
}

// ChangesRequest configures GET /v1/changes.
type ChangesRequest struct {
	Pages   []string
	Prefix  string
	Pattern string
	Since   string
	After   int64
	Limit   int
}

// ChangeParagraph describes one paragraph diff in a Change.
type ChangeParagraph struct {
	Kind    string `json:"kind"` // "added", "changed", or "removed"
	Section string `json:"section"`
	Text    string `json:"text,omitempty"`
	Before  string `json:"before,omitempty"`
}

// Change is one applied Wikipedia edit in the change feed.
type Change struct {
	ChangeID       int64             `json:"change_id"`
	PageID         int64             `json:"page_id"`
	Title          string            `json:"title"`
	Kind           string            `json:"kind"` // "created", "edited", "moved", or "removed"
	OldRevisionID  *int64            `json:"old_revision_id"`
	NewRevisionID  *int64            `json:"new_revision_id"`
	OldTitle       *string           `json:"old_title,omitempty"`
	ChangedAt      *time.Time        `json:"changed_at"`
	RecordedAt     time.Time         `json:"recorded_at"`
	URL            string            `json:"url"`
	DiffURL        string            `json:"diff_url,omitempty"`
	Paragraphs     []ChangeParagraph `json:"paragraphs,omitempty"`
	ParagraphsMore int               `json:"paragraphs_more,omitempty"`
	TextChanged    *bool             `json:"text_changed,omitempty"`
}

// ChangesResponse is returned by Client.Changes.
type ChangesResponse struct {
	Changes   []Change `json:"changes"`
	NextAfter int64    `json:"next_after"`
	RequestID string   `json:"request_id"`
}

// WatchRequest configures POST /v1/watches. Set CallbackURL and one of Page, Prefix, or Pattern.
type WatchRequest struct {
	Page        string `json:"page,omitempty"`
	Prefix      string `json:"prefix,omitempty"`
	Pattern     string `json:"pattern,omitempty"`
	CallbackURL string `json:"callback_url"`
}

// Watch describes a registered page or title-family webhook watch.
type Watch struct {
	ID           int64      `json:"id"`
	PageID       int64      `json:"page_id,omitempty"`
	Title        string     `json:"title,omitempty"`
	URL          string     `json:"url,omitempty"`
	Prefix       string     `json:"prefix,omitempty"`
	Pattern      string     `json:"pattern,omitempty"`
	CallbackURL  string     `json:"callback_url"`
	Secret       string     `json:"secret,omitempty"`
	Status       string     `json:"status"`
	CreatedAt    time.Time  `json:"created_at"`
	LastSentAt   *time.Time `json:"last_sent_at"`
	FailingSince *time.Time `json:"failing_since,omitempty"`
}

// WatchResponse is returned by Client.Watch.
type WatchResponse struct {
	Watch     Watch  `json:"watch"`
	RequestID string `json:"request_id"`
}

// WatchesResponse is returned by Client.Watches.
type WatchesResponse struct {
	Watches   []Watch `json:"watches"`
	RequestID string  `json:"request_id"`
}

// RequestKeyOptions configures RequestKey.
type RequestKeyOptions struct {
	BaseURL    string
	HTTPClient *http.Client
	// OnCode is called once the verification code is created. If nil, the message is printed to stdout.
	OnCode func(code, message string)
	// MaxWait is the maximum time to wait for email approval (default 15 minutes).
	MaxWait time.Duration
	// Sleep overrides the delay between polls (useful in tests).
	Sleep func(context.Context, time.Duration) error
}
