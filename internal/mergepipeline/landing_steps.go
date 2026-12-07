package mergepipeline

import (
	"log"
	"os"
	"path/filepath"
)

// ForQueueLanding is a copy of r that lands one queue entry: refresh, checks, merge, push, record.
// The base repository keeps its whole pipeline until a release recipe can make its releases.
func (r *Runner) ForQueueLanding(baseRepo string) *Runner {
	out := *r
	if sameFolder(r.Dir, baseRepo) {
		return &out
	}
	// The approval stays the caller's: a landing makes no release but its push is no less gated.
	facts := r.ReleaseFor
	out.ReleaseFor = func(id string) (ReleaseFacts, bool) {
		var f ReleaseFacts
		if facts != nil {
			f, _ = facts(id)
		}
		f.Size = releaseNone
		return f, true
	}
	out.PostShip = PostShipSettings{}
	res, err := r.resolve()
	if err != nil {
		return &out // Run resolves again and refuses with the reason
	}
	def := res.Definition
	def.Steps = r.landingSteps(res)
	// The run records this as a record, so where the steps really came from is logged.
	log.Printf("[merge-pipeline] queue landing of %s uses the %s pipeline: %s", r.Project, res.Source, redact(res.Reason))
	// A run takes its steps only from a Resolver, so the cut list is held as an unsaved record.
	out.Resolver = &Resolver{
		Records:  &RecordStore{records: map[string]Record{r.Project: {Project: r.Project, Definition: def}}},
		Settings: func(string) Settings { return Settings{SourceOrder: []string{string(SourceRecord)}} },
	}
	return &out
}

// landingSteps keeps the release actions: a run of release size none records them as skipped.
func (r *Runner) landingSteps(res Resolution) []Step {
	var out []Step
	for _, s := range res.Definition.Steps {
		switch {
		case s.Action == ActionDeployLatest:
		case s.Action == "" && s.Kind != KindTest && s.Kind != KindLint && s.Kind != KindCustom:
		// The built-in pipeline names a script that only some projects have.
		case s.Action == ActionCheckBranchVersions && res.Source == SourceDefault && !r.hasVersionCheck():
		default:
			out = append(out, s)
		}
	}
	return out
}

func (r *Runner) hasVersionCheck() bool {
	_, err := os.Stat(filepath.Join(r.scriptDir(), checkVersionScript))
	return !os.IsNotExist(err)
}

func sameFolder(a, b string) bool {
	if b == "" {
		return false
	}
	ai, aerr := os.Stat(a)
	bi, berr := os.Stat(b)
	if aerr != nil || berr != nil {
		return filepath.Clean(a) == filepath.Clean(b)
	}
	return os.SameFile(ai, bi)
}
