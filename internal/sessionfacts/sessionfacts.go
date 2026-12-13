// Package sessionfacts is what core code may know about a session, and the one rule that says it is done.
package sessionfacts

import (
	"context"
	"encoding/json"
	"time"

	"github.com/dmz006/datawatch/internal/whois"
	"github.com/dmz006/datawatch/internal/workarea"
)

type StartRequest struct {
	Area workarea.Area
	Task string
	// Level is text so that the level words are listed in one place only.
	Level string
	// Caller is recorded and never posted.
	Caller                  whois.Caller
	Role                    string
	Work                    Work
	Resource                Resource
	OneShot                 bool
	Name                    string
	TaskTitle               string
	Env                     Env
	Git                     bool
	WriteScope              []string
	RequireExistingWorktree bool
}

type Work struct {
	AutomatonID, StoryID, TaskID string
}

type Resource struct {
	Backend, Model, Effort, ClaudeEffort, ThinkingLevel string
	Node                                                string
	NodeAdvisory                                        bool
	// WorkerProfile is the profile's JSON object; nil posts none, and an applied empty profile is `{}`.
	WorkerProfile                               json.RawMessage
	PermissionMode, LSPLanguage, ProjectProfile string
}

type Env struct {
	ScrubTmux bool
}

// Handle has no terminal name, log path or folder, so that no caller can read a session around Facts.
type Handle struct {
	ID, ShortID, Machine        string
	StartedAt                   time.Time
	BackendFamily, Role         string
	Work                        Work
	Node, ProfileFallbackReason string
}

// Source names where a fact came from, so that facts still read from the screen can be counted.
type Source string

const (
	SourceRecord       Source = "record"
	SourceFinishSignal Source = "finish_signal"
	SourceHook         Source = "hook"
	SourceChannel      Source = "channel"
	SourceScreenBackup Source = "screen_backup"
)

// Want asks for a fact that costs a read of its own.
type Want string

const (
	WantOutput      Want = "output"
	WantBusy        Want = "busy"
	WantWorkChanged Want = "work_changed"
	WantStarted     Want = "started"
)

type Facts struct {
	Alive        AliveFact
	LastActivity ActivityFact
	Output       OutputFact
	Busy         BusyFact
	WorkChanged  WorkChangedFact
	State        StateFact
}

type AliveFact struct {
	Alive  bool
	Source Source
}

type ActivityFact struct {
	At     time.Time
	Source Source
}

type OutputFact struct {
	Read   bool
	Text   string
	Source Source
}

type BusyFact struct {
	Read, Busy bool
	Source     Source
}

// WorkChangedFact is one reading of the work folder; a change shows only between two readings.
type WorkChangedFact struct {
	Read              bool
	Fingerprint, Head string
	Source            Source
}

type StateFact struct {
	Word            string
	Since           time.Time
	Source          Source
	AgentStarted    StartedMark
	FinishSignalled Mark
	CompletionLine  Mark
	Lost            LostMark
}

type Mark struct {
	Set    bool
	Source Source
}

type StartedMark struct {
	Mark
	Read bool
}

type LostMark struct {
	Mark
	// Reason stays an error so that a caller can still tell the kinds apart.
	Reason error
}

type EndNote struct {
	Caller, Reason string
	RemoveRecord   bool
}

type Input struct {
	Text, Source  string
	HoldWhileBusy bool
}

type Filter struct {
	AutomatonID, Name string
	LiveOnly          bool
}

// Sessions is for core code only. Every method accepts a Handle that holds only an ID.
type Sessions interface {
	Start(ctx context.Context, req StartRequest) (Handle, error)
	Facts(ctx context.Context, h Handle, wants ...Want) (Facts, error)
	End(ctx context.Context, h Handle, note EndNote) error
	Send(ctx context.Context, h Handle, in Input) error
	List(ctx context.Context, f Filter) ([]Handle, error)
}

type Verdict int

const (
	NotDone Verdict = iota
	EndedWell
	EndedBadly
)

// Done reads only its arguments. The completion line ends any unended state: an interactive worker never reaches complete.
func Done(f Facts, _ time.Time) (Verdict, string) {
	switch word := f.State.Word; {
	case word == "complete":
		return EndedWell, "state complete"
	case word == "failed" || word == "killed":
		if f.State.Lost.Reason != nil {
			return EndedBadly, "state " + word + ": " + f.State.Lost.Reason.Error()
		}
		return EndedBadly, "state " + word
	case f.State.CompletionLine.Set:
		return EndedWell, "completion line seen in state " + word
	default:
		return NotDone, "state " + word
	}
}
