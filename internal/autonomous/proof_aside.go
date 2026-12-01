package autonomous

import "time"

// ProofAside is completion proof that no longer counts, kept as history.
type ProofAside struct {
	At            time.Time  `json:"at"`
	Actor         string     `json:"actor,omitempty"`
	Why           string     `json:"why,omitempty"`
	MergeCommit   string     `json:"merge_commit,omitempty"`
	MergedAt      *time.Time `json:"merged_at,omitempty"`
	Release       string     `json:"merged_in_release,omitempty"`
	ShippedSource string     `json:"shipped_source,omitempty"`
	Landing       *Landing   `json:"landing,omitempty"`
}

// setProofAsideLocked moves p's current completion proof to its history. A
// landing record is proof only when it reads landed; any other stays. The
// caller holds the store lock. Today only the forced run calls it.
func setProofAsideLocked(p *PRD, actor, why string, at time.Time) {
	landed := landingLanded(p)
	if p.MergeCommit == "" && p.MergedAt == nil && p.MergedInRelease == "" && p.ShippedSource == "" && !landed {
		return
	}
	e := ProofAside{At: at, Actor: actor, Why: why, MergeCommit: p.MergeCommit, MergedAt: p.MergedAt,
		Release: p.MergedInRelease, ShippedSource: p.ShippedSource}
	if landed {
		e.Landing, p.Landing = p.Landing, nil
	}
	p.ProofHistory = append(p.ProofHistory, e)
	p.MergeCommit, p.MergedAt, p.MergedInRelease, p.ShippedSource = "", nil, "", ""
}
