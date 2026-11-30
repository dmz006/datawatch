// What datawatch asks an independent reviewer and drafter, and what they may
// answer. Nothing here lets a caller submit an answer: datawatch reads only
// runs it started.

package acceptance

import (
	"context"
	"time"
)

// ReviewRun says who answered.
type ReviewRun struct {
	// ID names the run datawatch started.
	ID string `json:"id"`
	// SessionID and ParentSessionID are set when the run was a session.
	SessionID       string `json:"session_id,omitempty"`
	ParentSessionID string `json:"parent_session_id,omitempty"`
	// Model is the model that answered, as the run reports it.
	Model string `json:"model"`
}

// Source is a text datawatch itself read or saved and hands to the reviewer.
type Source struct {
	// ID is "work:<path>", or "source:<name>" for a text datawatch saved.
	ID   string
	Text string
}

// JudgeRequest is one run over every judged item of a request.
type JudgeRequest struct {
	RequestID string
	Ask       string
	Items     []Item
	Subject   Subject
	Material  []Source
	// Doers may not review: they hold or held the work, or changed its list.
	Doers []string
}

// JudgeReply answers every item of a JudgeRequest.
type JudgeReply struct {
	Run      ReviewRun
	Items    []ReviewReply
	InputCut bool
}

// RunReviewer answers all of a request's judged items in one run. datawatch
// builds the material itself and checks every quote against it.
type RunReviewer interface {
	Reviewer
	ReviewItems(ctx context.Context, req JudgeRequest) (JudgeReply, error)
}

// Availability lets a wired reviewer say why it cannot be used now.
type Availability interface {
	Unavailable() string
}

// ChangedFile is one file that differs between two versions.
type ChangedFile struct {
	Path    string
	Deleted bool
	Content []byte
}

// Differ reads what changed between two versions. A change too large or of a
// kind that cannot be read whole is an error.
type Differ interface {
	Changes(ctx context.Context, from, to Subject, limit int) (files []ChangedFile, diff string, err error)
}

// ListCheckRequest asks what in the ask has no item.
type ListCheckRequest struct {
	RequestID string
	Ask       string
	// Sentences are datawatch's own split of the ask; each needs an answer.
	Sentences []string
	Items     []Item
	Doers     []string
}

// AskAnswer answers one numbered sentence, counted from 1.
type AskAnswer struct {
	N       int      `json:"n"`
	Covered bool     `json:"covered"`
	Items   []string `json:"items"`
}

// WeakItem is an item that cannot be judged or would pass without the ask
// being met.
type WeakItem struct {
	Item string `json:"item"`
	Why  string `json:"why"`
}

// ListCheckReply is the answer. Missing and Satisfies must be present: silence
// is not "nothing is missing".
type ListCheckReply struct {
	Run       ReviewRun
	Asks      []AskAnswer
	Missing   []string
	Satisfies *bool
	Weak      []WeakItem
	InputCut  bool
}

// ListCheck is one stored check of whether a list covers its ask.
type ListCheck struct {
	Hash     string     `json:"hash"`
	Settings string     `json:"settings"`
	Complete bool       `json:"complete"`
	Reason   string     `json:"reason,omitempty"`
	Missing  []string   `json:"missing,omitempty"`
	Weak     []WeakItem `json:"weak,omitempty"`
	Run      ReviewRun  `json:"run"`
	At       time.Time  `json:"at"`
	Infra    bool       `json:"infra,omitempty"`
	Tries    int        `json:"tries,omitempty"`
}

// ListReviewer checks a list against its ask.
type ListReviewer interface {
	CheckList(ctx context.Context, req ListCheckRequest) (ListCheckReply, error)
}

// ListChange is one difference from the list as first fixed.
type ListChange struct {
	ID     string
	Kind   string // added or altered
	Before *Item
	After  Item
}

// ChangeRequest asks whether changes drop or weaken part of the ask.
type ChangeRequest struct {
	RequestID string
	Ask       string
	Changes   []ListChange
	Doers     []string
}

// Effects a change can have on the request.
const (
	EffectKeeps      = "keeps"
	EffectReduces    = "reduces"
	EffectCannotTell = "cannot_tell"
)

// ChangeEffect answers one change.
type ChangeEffect struct {
	ID     string `json:"id"`
	Effect string `json:"effect"`
	Why    string `json:"why"`
}

// ChangeReply answers every change of a ChangeRequest.
type ChangeReply struct {
	Run      ReviewRun
	Answers  []ChangeEffect
	InputCut bool
}

// ChangeCheck is one stored review of a changed list.
type ChangeCheck struct {
	Hash     string    `json:"hash"`
	Settings string    `json:"settings"`
	Keeps    bool      `json:"keeps"`
	Reduces  []string  `json:"reduces,omitempty"`
	Reason   string    `json:"reason,omitempty"`
	Run      ReviewRun `json:"run"`
	At       time.Time `json:"at"`
	Infra    bool      `json:"infra,omitempty"`
	Tries    int       `json:"tries,omitempty"`
}

// ChangeReviewer reviews a changed list.
type ChangeReviewer interface {
	ReviewChanges(ctx context.Context, req ChangeRequest) (ChangeReply, error)
}

// DraftRequest asks for items for the parts of an ask that have none.
type DraftRequest struct {
	RequestID     string
	Ask           string
	Uncovered     []string
	Items         []Item
	ProjectChecks []string
	Doers         []string
}

// DraftItem is one proposed item. It has no field that could carry a command.
type DraftItem struct {
	ID        string `json:"id"`
	Statement string `json:"statement"`
	From      string `json:"from"`
	Method    string `json:"method"`
	Effect    string `json:"effect,omitempty"`
}

// DraftReply is what the drafter proposes.
type DraftReply struct {
	Run   ReviewRun
	Items []DraftItem
}

// Drafter proposes items before a list is fixed.
type Drafter interface {
	Draft(ctx context.Context, req DraftRequest) (DraftReply, error)
}

// Rejected is a proposal datawatch did not take.
type Rejected struct {
	ID  string `json:"id"`
	Why string `json:"why"`
}

// ModelRequest is one call of a reviewer model.
type ModelRequest struct {
	Model   string
	Purpose string // review, list_check, change_review or draft
	Prompt  string
	Doers   []string
}

// ModelAnswer is what the run returned and who ran it.
type ModelAnswer struct {
	RunID, SessionID, ParentSessionID string
	Model                             string
	Text                              string
	InputCut                          bool
}

// ReviewBackend starts a fresh run of a model for datawatch. It is the point
// where the daemon plugs a reviewer in; nothing is plugged in yet.
type ReviewBackend interface {
	Run(ctx context.Context, req ModelRequest) (ModelAnswer, error)
	Held() (reason string, until time.Time, held bool)
}

// SupervisorFacts is what decides where a list's gaps go.
type SupervisorFacts struct {
	// Holder is the session that holds the project's supervisor role.
	Holder string
	// Defined says the project has a supervisor definition to start.
	Defined          bool
	GlobalPause      bool
	ProjectPause     bool
	SupervisorPaused bool
	// SpendingHold covers usage back-off, the burn guard and budget holds.
	SpendingHold    bool
	StartInProgress bool
	Starts          int
	WaitingSince    time.Time
}
