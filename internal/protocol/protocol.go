// Package protocol holds the wire types shared by chit-server, chitd and the
// CLI. docs/design.md describes the same contract in prose; the Android app
// mirrors these shapes.
package protocol

import "encoding/json"

// Collections that clients write through ops.
const (
	Notes     = "notes"
	Items     = "items"
	Labels    = "labels"
	NoteState = "note_state"
	Members   = "note_members"
	// Attachments are created by upload (POST /notes/{id}/attachments);
	// ops can only set deleted.
	Attachments = "attachments"
)

// Op sets one field of one record. For note_state, ID is the note's id: each
// user has exactly one state row per note, and the server finds it.
type Op struct {
	Collection string          `json:"collection"`
	ID         string          `json:"id"`
	Field      string          `json:"field"`
	Value      json.RawMessage `json:"value"`
	HLC        string          `json:"hlc"`
	// Base is the clock of the value an edit of free text (a title, a
	// body, an item's text) started from. If someone else wrote the field
	// since, the server merges the two edits instead of keeping the later.
	Base string `json:"base,omitempty"`
}

type OpsRequest struct {
	Device string `json:"device"`
	Ops    []Op   `json:"ops"`
}

// OpResult reports one op, in request order. Stale means a newer write already
// holds the field; the client keeps the value it gets from the feed.
type OpResult struct {
	Applied bool   `json:"applied"`
	Stale   bool   `json:"stale,omitempty"`
	Error   string `json:"error,omitempty"`
	// Merged: the edit was joined with another made meanwhile; the result
	// comes back on the feed, to the sender too.
	Merged bool `json:"merged,omitempty"`
}

type OpsResponse struct {
	Seq     int64      `json:"seq"`
	Results []OpResult `json:"results"`
}

// Change kinds in the feed.
const (
	// KindSet: one field changed. Field, Value and HLC are set.
	KindSet = "set"
	// KindRecord: a whole record, sent on create and when a note is shared
	// with someone. Value is the record (Note, Item, Member, State or Label).
	KindRecord = "record"
	// KindRemove: the record is gone (a membership that ended).
	KindRemove = "remove"
	// KindRevoke: the reader lost access to note Record; drop it locally.
	KindRevoke = "revoke"
)

type Change struct {
	Seq        int64           `json:"seq"`
	Kind       string          `json:"kind"`
	Collection string          `json:"collection"`
	Record     string          `json:"record"`
	Field      string          `json:"field,omitempty"`
	Value      json.RawMessage `json:"value,omitempty"`
	HLC        string          `json:"hlc,omitempty"`
	By         string          `json:"by,omitempty"`
}

type ChangesResponse struct {
	Changes []Change `json:"changes"`
	// Seq is the cursor for the next request.
	Seq int64 `json:"seq"`
	// More is true when the page was full; ask again from Seq.
	More bool `json:"more"`
}

// Clocks maps field name to the HLC of that field's last write.
type Clocks map[string]string

// Sensitive states on notes. Any active lock ("user", "auto", "ai") keeps the
// note and its attachments off external AI models, embeddings, link fetches and
// MCP while leaving the note's own words in the server's local keyword index.
const (
	SensitiveNone = ""
	SensitiveUser = "user"
	SensitiveAuto = "auto"
	SensitiveAI   = "ai"
	SensitiveOff  = "off"
)

// IsSensitive reports whether v is an active sensitive lock.
func IsSensitive(v string) bool {
	return v == SensitiveUser || v == SensitiveAuto || v == SensitiveAI
}

type Note struct {
	ID        string `json:"id"`
	Owner     string `json:"owner"`
	Kind      string `json:"kind"`
	Title     string `json:"title"`
	Body      string `json:"body"`
	Color     string `json:"color"`
	Sensitive string `json:"sensitive,omitempty"`
	Trashed   string `json:"trashed"`
	Deleted   bool   `json:"deleted"`
	Clocks    Clocks `json:"clocks"`
	Created   string `json:"created"`
	Updated   string `json:"updated"`
}

type Item struct {
	ID      string `json:"id"`
	Note    string `json:"note"`
	Text    string `json:"text"`
	Checked bool   `json:"checked"`
	Order   string `json:"order"`
	Indent  int    `json:"indent"`
	Deleted bool   `json:"deleted"`
	Clocks  Clocks `json:"clocks"`
}

type Member struct {
	ID   string `json:"id"`
	Note string `json:"note"`
	User string `json:"user"`
	Role string `json:"role"`
}

type State struct {
	Note         string   `json:"note"`
	Pinned       bool     `json:"pinned"`
	Archived     bool     `json:"archived"`
	Labels       []string `json:"labels"`
	Reminder     string   `json:"reminder"`
	ReminderDone bool     `json:"reminder_done"`
	// Order is where this user put the note on their board (a fractional
	// key, as items use); "" until they move it, which sorts it on top.
	Order  string `json:"order"`
	Clocks Clocks `json:"clocks"`
}

type Label struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Deleted bool   `json:"deleted"`
	Clocks  Clocks `json:"clocks"`
}

// Attachment is a file on a note. File is the stored filename; download it
// from /api/files/attachments/{ID}/{File}?token=<file token>, adding
// &thumb=320x320 or &thumb=1080x0 for an image preview.
// MaxAttachmentSize is the largest file an attachment may hold, 250 MB.
const MaxAttachmentSize int64 = 250 << 20

type Attachment struct {
	ID      string `json:"id"`
	Note    string `json:"note"`
	File    string `json:"file"`
	Name    string `json:"name"`
	Size    int64  `json:"size"`
	Type    string `json:"type"`
	Deleted bool   `json:"deleted"`
	Clocks  Clocks `json:"clocks"`
	Created string `json:"created"`

	// A video's poster frame (a JPEG, downloaded like File, thumbnails
	// included), its picture's size as it plays, and its length in
	// seconds. Empty when the server could not read the video.
	Poster   string  `json:"poster,omitempty"`
	Width    int     `json:"width,omitempty"`
	Height   int     `json:"height,omitempty"`
	Duration float64 `json:"duration,omitempty"`

	// Set only in chitd's replica, for a file still waiting to upload: the
	// server never sends them.
	Pending bool   `json:"pending,omitempty"`
	Local   string `json:"local,omitempty"`
}

// FilePath is the download path for an attachment, without the token.
func (a Attachment) FilePath() string {
	return "/api/files/" + Attachments + "/" + a.ID + "/" + a.File
}

// Snapshot is everything the caller can see, as of Seq. Deleted records are
// left out. A client that gets a reset event replaces its replica with this.
type Snapshot struct {
	Seq     int64    `json:"seq"`
	Notes   []Note   `json:"notes"`
	Items   []Item   `json:"items"`
	Members []Member `json:"members"`
	State   []State  `json:"state"`
	Labels  []Label  `json:"labels"`

	Attachments []Attachment `json:"attachments"`
}

// InviteRequest asks the server to invite someone by email, optionally
// sharing a note with them once they join.
type InviteRequest struct {
	Email string `json:"email"`
	Note  string `json:"note,omitempty"`
	Role  string `json:"role,omitempty"`
}

// Invite is a pending invite, as its inviter sees it.
type Invite struct {
	ID      string `json:"id"`
	Email   string `json:"email"`
	Note    string `json:"note,omitempty"`
	Role    string `json:"role,omitempty"`
	Expires string `json:"expires"`
}

// InviteResponse is what an invite made: the link to send (shown once),
// whether the server emailed it, or, when the email already had an
// account, that account (and the note shared with it).
type InviteResponse struct {
	Link     string  `json:"link,omitempty"`
	Emailed  bool    `json:"emailed"`
	Existing bool    `json:"existing,omitempty"`
	User     string  `json:"user,omitempty"`
	Invite   *Invite `json:"invite,omitempty"`
}

// InviteLookup is what the invite's page shows before joining.
type InviteLookup struct {
	Email   string `json:"email"`
	Inviter string `json:"inviter"`
	Note    string `json:"note,omitempty"` // the shared note's title
	Expires string `json:"expires"`
}

// AcceptRequest joins with an invite.
type AcceptRequest struct {
	Name     string `json:"name"`
	Password string `json:"password"`
}

type ShareRequest struct {
	User string `json:"user"`
	Role string `json:"role"`
}

// MaxUploadChunk is the most one piece of a chunked upload may carry.
// Clients send UploadChunk: small enough that a slow uplink finishes a
// piece well inside a proxy's one-minute limit.
const (
	MaxUploadChunk int64 = 16 << 20
	UploadChunk    int64 = 4 << 20
)

// UploadStart opens a chunked upload of a file on a note, or resumes one.
type UploadStart struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Size int64  `json:"size"`
}

// UploadState is where a chunked upload stands: Offset bytes are on the
// server. Once the last piece lands, Attachment is the file and Seq the
// feed position of its record change.
type UploadState struct {
	Offset     int64       `json:"offset"`
	Seq        int64       `json:"seq,omitempty"`
	Attachment *Attachment `json:"attachment,omitempty"`
}

type AttachResponse struct {
	Seq        int64      `json:"seq"`
	Attachment Attachment `json:"attachment"`
}

type SeqResponse struct {
	Seq int64 `json:"seq"`
}

// Person is an account on the instance.
type Person struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
}

// LinkPreview is what the server read from a linked page, from
// GET /api/chit/preview?url=. Image, when set, is a public path to the
// page's picture (add ?thumb=160x160 or ?thumb=640x0); Kind is "video" for
// a video page such as YouTube's, else "page".
type LinkPreview struct {
	URL         string `json:"url"`
	Kind        string `json:"kind"`
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	Site        string `json:"site,omitempty"`
	Image       string `json:"image,omitempty"`
	ImageWidth  int    `json:"imageWidth,omitempty"`
	ImageHeight int    `json:"imageHeight,omitempty"`
}

// Search. GET /api/chit/search?q=… answers a SearchResponse.

// Where a search was answered, in SearchResponse.Mode.
const (
	SearchHybrid  = "hybrid"  // the server: keywords and meaning together
	SearchLexical = "lexical" // the server: keywords only
	SearchLocal   = "local"   // this device's own copy, when the server can't be reached
)

// What a match was found in (SearchMatch.Source), and what a degraded
// answer names as not searched (SearchResponse.Missing).
const (
	SourceTitle      = "title"
	SourceBody       = "body"
	SourceItems      = "items"
	SourceLink       = "link"       // a linked page's title and description
	SourceOCR        = "ocr"        // words in a picture or a drawing
	SourceCaption    = "caption"    // what a picture or a video shows
	SourceTranscript = "transcript" // what is said in a video or a recording
	SourceSemantic   = "semantic"   // close in meaning, no shared word needed
	SourceLabel      = "label"      // one of the caller's own label names; local search only
)

// SearchResponse is one answer to a search, whoever gave it: the server, or
// a device searching its own copy. Degraded says the answer covers less
// than this server's search normally does, Missing what it did not look in.
type SearchResponse struct {
	Results        []SearchResult `json:"results"`
	Mode           string         `json:"mode"`
	Degraded       bool           `json:"degraded"`
	DegradedReason string         `json:"degraded_reason,omitempty"`
	Missing        []string       `json:"missing"`
}

// SearchResult is one note that matched, best first. Trashed notes come
// back flagged rather than left out: the client knows which shelf it is
// showing.
type SearchResult struct {
	Note    string        `json:"note_id"`
	Score   float64       `json:"score"`
	Trashed bool          `json:"trashed,omitempty"`
	Matches []SearchMatch `json:"matches"`
}

// SearchMatch is one place a note matched. Attachment names the file, when
// the match is in one.
type SearchMatch struct {
	Source     string `json:"source"`
	Snippet    string `json:"snippet,omitempty"`
	Attachment string `json:"attachment,omitempty"`
}

// Suggested labels. GET /api/chit/suggestions answers a SuggestionsResponse;
// a new one also arrives on the stream as `event: suggestion`.

// Suggestion statuses.
const (
	SuggestionPending   = "pending"
	SuggestionAccepted  = "accepted"
	SuggestionDismissed = "dismissed"
)

// Suggestion is a label the server suggests for one of the caller's notes:
// Label, the id of a label they have, or Name, a new one to make. Never
// both. Others are more of their labels that might fit, best first, for a
// picker's first rows.
type Suggestion struct {
	ID          string            `json:"id"`
	Note        string            `json:"note"`
	Label       string            `json:"label,omitempty"`
	Name        string            `json:"name,omitempty"`
	Probability float64           `json:"probability"`
	Others      []SuggestionScore `json:"others"`
	Status      string            `json:"status"`
	Created     string            `json:"created"`
}

// SuggestionScore is how well a note fits one of the caller's labels.
type SuggestionScore struct {
	Label       string  `json:"label"`
	Probability float64 `json:"probability"`
}

// SuggestionsResponse is the caller's pending suggestions, newest first,
// and whether they have suggestions on. Available is false on a server that
// has no model to ask: there will be none, whatever Enabled says.
type SuggestionsResponse struct {
	Available   bool         `json:"available"`
	Enabled     bool         `json:"enabled"`
	Suggestions []Suggestion `json:"suggestions"`
}

// SuggestionAnswer is the body of POST /api/chit/suggestions/{id}: what the
// person did with a suggestion. Label is the label they filed the note
// under when they accepted (the one offered, another, or one just made
// from the offered name).
type SuggestionAnswer struct {
	Status string `json:"status"`
	Label  string `json:"label,omitempty"`
}

// SuggestionSettings is the body of POST /api/chit/suggestions/settings.
type SuggestionSettings struct {
	Enabled bool `json:"enabled"`
}

// Features is what GET /api/chit/features answers: which of the optional,
// model-backed parts this server has turned on. A server from before any
// of them has no such route.
type Features struct {
	SearchByMeaning  bool `json:"search_by_meaning"`
	ReadsMedia       bool `json:"reads_media"`
	LabelSuggestions bool `json:"label_suggestions"`
}
