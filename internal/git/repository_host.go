package git

import (
	"context"
	"errors"
)

// ErrHostUnreachable means the call got no answer, so nothing is known about the host's state.
var ErrHostUnreachable = errors.New("git: repository host unreachable")

// ErrBranchMoved refuses a push or delete when the branch is not at the commit the caller holds,
// so commits the caller has not seen are never sent or removed.
var ErrBranchMoved = errors.New("git: branch is not at the expected commit")

type Target struct {
	Host   GitHostConfig
	Repo   string // "owner/repo"
	Dir    string // datawatch's own copy of the project
	Remote string
}

// RepositoryHost is all that pull-request landing asks of a host. It has no merge operation:
// the host's merge is recorded, never made. An adapter may serve several reads from one host call.
type RepositoryHost interface {
	// A refused push is an answer with its Kind set, not an error.
	PushBranch(ctx context.Context, t Target, branch, expectedTip string) (PushAnswer, error)
	OpenPullRequest(ctx context.Context, t Target, base, head, title, body string) (PullRequest, error)
	ReadChecks(ctx context.Context, t Target, id string) (ChecksAnswer, error)
	ReadReview(ctx context.Context, t Target, id string) (ReviewAnswer, error)
	ReadMerge(ctx context.Context, t Target, id string) (MergeAnswer, error)
	ClosePullRequest(ctx context.Context, t Target, id string) (CloseAnswer, error)
	DeleteBranch(ctx context.Context, t Target, branch, expectedTip string) (DeleteAnswer, error)
}

// PushAnswer is the push outcome plus the tip the remote shows afterwards ("" when it has no such branch).
type PushAnswer struct {
	PushResult
	RemoteTip string
}

type PullRequest struct {
	ID  string
	URL string
}

// ChecksState uses the words PullRequestChecks already answers.
type ChecksState string

const (
	ChecksPending ChecksState = "pending"
	ChecksSuccess ChecksState = "success"
	ChecksFailure ChecksState = "failure"
)

type ChecksAnswer struct {
	State ChecksState
	Count int
}

type ReviewRequirement string

const (
	ReviewRequiredYes     ReviewRequirement = "yes"
	ReviewRequiredNo      ReviewRequirement = "no"
	ReviewRequiredUnknown ReviewRequirement = "unknown"
)

type ReviewState string

const (
	ReviewNone             ReviewState = "none"
	ReviewPending          ReviewState = "pending"
	ReviewApproved         ReviewState = "approved"
	ReviewChangesRequested ReviewState = "changes_requested"
)

type Mergeability string

const (
	MergeableYes       Mergeability = "yes"
	MergeableConflicts Mergeability = "conflicts"
	MergeableUnknown   Mergeability = "unknown"
)

type ReviewAnswer struct {
	Required  ReviewRequirement
	State     ReviewState
	Mergeable Mergeability
}

type PullRequestState string

const (
	PullRequestOpen   PullRequestState = "open"
	PullRequestMerged PullRequestState = "merged"
	PullRequestClosed PullRequestState = "closed"
)

type MergeMethod string

const (
	MergeMethodCommit  MergeMethod = "merge_commit"
	MergeMethodSquash  MergeMethod = "squash"
	MergeMethodRebase  MergeMethod = "rebase"
	MergeMethodUnknown MergeMethod = "unknown"
)

// MergeAnswer is the host's merge record; the last three fields are set only when State is merged.
// Head is the branch commit the host recorded at the merge, which may not be the one datawatch pushed.
type MergeAnswer struct {
	State       PullRequestState
	MergeCommit string
	Method      MergeMethod
	Head        string
}

type CloseAnswer struct {
	AlreadyClosed bool
}

// DeleteAnswer is the result of a branch delete. A host may delete the branch itself on merge,
// so AlreadyGone is a success.
type DeleteAnswer struct {
	AlreadyGone bool
}
