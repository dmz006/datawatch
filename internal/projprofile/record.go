// Package projprofile is the record of how a registered project is built,
// checked, landed and released. It is not internal/profile's clone profile.
package projprofile

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"path"
	"slices"
	"strings"
	"unicode"
)

// LandingKind is how a project's work reaches its default branch.
type LandingKind string

// change_review and patch_mail are known later kinds, added by a deliberate
// change when a project needs one; until then they are refused.
const (
	LandingDirect          LandingKind = "direct"
	LandingPullRequest     LandingKind = "pull_request"
	LandingForkPullRequest LandingKind = "fork_pull_request"
	LandingNone            LandingKind = "none"
)

// MergeMethod is how the project joins a branch.
type MergeMethod string

// The merge methods.
const (
	MergeCommit MergeMethod = "merge_commit"
	MergeSquash MergeMethod = "squash"
	MergeRebase MergeMethod = "rebase"
)

// CheckKind is what a check of the project does.
type CheckKind string

// The check kinds.
const (
	CheckBuild   CheckKind = "build"
	CheckTest    CheckKind = "test"
	CheckSmoke   CheckKind = "smoke"
	CheckVersion CheckKind = "version"
	CheckDeploy  CheckKind = "deploy"
	CheckOther   CheckKind = "other"
)

// ReleaseRecipe is how the project releases.
type ReleaseRecipe string

// The release recipes.
const (
	ReleaseTag           ReleaseRecipe = "tag"
	ReleaseTagAndHost    ReleaseRecipe = "tag_and_host_release"
	ReleaseProjectCI     ReleaseRecipe = "project_ci"
	ReleaseChangelogOnly ReleaseRecipe = "changelog_only"
	ReleaseNothingToShip ReleaseRecipe = "none"
)

// RealUseKind is what using the project for real means.
type RealUseKind string

// The kinds of real use.
const (
	RealUseBrowser      RealUseKind = "browser"
	RealUseEmulator     RealUseKind = "emulator"
	RealUseHostInstance RealUseKind = "host_instance"
	RealUsePersonStep   RealUseKind = "person_step"
	RealUseNone         RealUseKind = "none"
)

// Mark says how sure a field's value is.
type Mark string

// The marks.
const (
	MarkFound        Mark = "found"
	MarkInferred     Mark = "inferred"
	MarkNothingFound Mark = "nothing_found"
)

// Check is one command the project's work is checked with.
type Check struct {
	Name    string    `json:"name"`
	Kind    CheckKind `json:"kind"`
	Command string    `json:"command"`
	Source  string    `json:"source,omitempty"`
}

// RealUse is how the project is tried for real.
type RealUse struct {
	Kind        RealUseKind `json:"kind,omitempty"`
	Description string      `json:"description,omitempty"`
	Command     string      `json:"command,omitempty"`
}

// Setting is one limit or share, carried as written.
type Setting struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// Evidence is the place in the repository a value was read from.
type Evidence struct {
	File     string `json:"file"`
	Line     int    `json:"line,omitempty"`
	FileHash string `json:"file_hash"`
	Commit   string `json:"commit,omitempty"`
}

// Provenance is the mark and evidence of one field.
type Provenance struct {
	Mark     Mark       `json:"mark"`
	Evidence []Evidence `json:"evidence,omitempty"`
}

// Profile is the content of a project profile. An unset field means nothing
// is recorded for it.
type Profile struct {
	Repository     string        `json:"repository,omitempty"`
	DefaultBranch  string        `json:"default_branch,omitempty"`
	Pack           string        `json:"pack,omitempty"`
	PackProfile    string        `json:"pack_profile,omitempty"`
	Overlay        string        `json:"overlay,omitempty"`
	LandingKind    LandingKind   `json:"landing_kind,omitempty"`
	MergeMethod    MergeMethod   `json:"merge_method,omitempty"`
	TargetBranches []string      `json:"target_branches,omitempty"`
	Checks         []Check       `json:"checks,omitempty"`
	ReleaseRecipe  ReleaseRecipe `json:"release_recipe,omitempty"`
	RealUse        RealUse       `json:"real_use"`
	Limits         []Setting     `json:"limits,omitempty"`
	Shares         []Setting     `json:"shares,omitempty"`
	// Provenance is keyed by the JSON name of the field it speaks for.
	Provenance map[string]Provenance `json:"provenance,omitempty"`
}

var fieldNames = []string{"repository", "default_branch", "pack", "pack_profile", "overlay", "landing_kind",
	"merge_method", "target_branches", "checks", "release_recipe", "real_use", "limits", "shares"}

// Hash identifies the exact content, evidence included.
func (p Profile) Hash() string {
	raw, _ := json.Marshal(p) // strings, ints, slices and string-keyed maps: cannot fail
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func refuse(field, format string, a ...any) error {
	return fmt.Errorf("project profile: %s: "+format, append([]any{field}, a...)...)
}

func oneOf[T ~string](field string, v T, allowed ...T) error {
	if v == "" || slices.Contains(allowed, v) {
		return nil
	}
	words := make([]string, len(allowed))
	for i, a := range allowed {
		words[i] = string(a)
	}
	return refuse(field, "%q is not one of %s", v, strings.Join(words, ", "))
}

func singleLine(field, v string) error {
	if v != strings.TrimSpace(v) || strings.ContainsFunc(v, unicode.IsControl) {
		return refuse(field, "must be one line with no space around it")
	}
	return nil
}

func branchName(field, v string) error {
	if strings.HasPrefix(v, "-") || strings.Contains(v, "..") ||
		strings.ContainsFunc(v, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return refuse(field, "%q is not a branch name", v)
	}
	return nil
}

// Validate refuses a value outside the lists, or a shape that cannot be used.
func (p Profile) Validate() error {
	for _, f := range [][2]string{{"repository", p.Repository}, {"pack", p.Pack},
		{"pack_profile", p.PackProfile}, {"overlay", p.Overlay}} {
		if err := singleLine(f[0], f[1]); err != nil {
			return err
		}
	}
	// Secrets are never copied into records, and the refusal must not repeat one.
	if u, err := url.Parse(p.Repository); err == nil && u.User != nil {
		// On a web address the user name alone is often an access token.
		if _, has := u.User.Password(); has || u.Scheme == "http" || u.Scheme == "https" {
			return refuse("repository", "the address carries a sign-in; record it without one")
		}
	}
	if err := branchName("default_branch", p.DefaultBranch); err != nil {
		return err
	}
	if err := oneOf("landing_kind", p.LandingKind, LandingDirect, LandingPullRequest, LandingForkPullRequest, LandingNone); err != nil {
		return err
	}
	if err := oneOf("merge_method", p.MergeMethod, MergeCommit, MergeSquash, MergeRebase); err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, b := range p.TargetBranches {
		if b == "" || seen[b] {
			return refuse("target_branches", "each branch is named once")
		}
		seen[b] = true
		if err := branchName("target_branches", b); err != nil {
			return err
		}
	}
	if err := validateChecks(p.Checks); err != nil {
		return err
	}
	if err := oneOf("release_recipe", p.ReleaseRecipe, ReleaseTag, ReleaseTagAndHost, ReleaseProjectCI,
		ReleaseChangelogOnly, ReleaseNothingToShip); err != nil {
		return err
	}
	if err := oneOf("real_use", p.RealUse.Kind, RealUseBrowser, RealUseEmulator, RealUseHostInstance,
		RealUsePersonStep, RealUseNone); err != nil {
		return err
	}
	if p.RealUse.Kind == "" && (p.RealUse.Description != "" || p.RealUse.Command != "") {
		return refuse("real_use", "a description or command needs a kind")
	}
	if err := validateSettings("limits", p.Limits); err != nil {
		return err
	}
	if err := validateSettings("shares", p.Shares); err != nil {
		return err
	}
	return validateProvenance(p.Provenance)
}

func validateChecks(checks []Check) error {
	seen := map[string]bool{}
	for _, c := range checks {
		if strings.TrimSpace(c.Name) == "" || seen[c.Name] {
			return refuse("checks", "each check has its own name")
		}
		seen[c.Name] = true
		if c.Kind == "" {
			return refuse("checks", "%q has no kind", c.Name)
		}
		if err := oneOf("checks", c.Kind, CheckBuild, CheckTest, CheckSmoke, CheckVersion, CheckDeploy, CheckOther); err != nil {
			return err
		}
		if strings.TrimSpace(c.Command) == "" {
			return refuse("checks", "%q has no command", c.Name)
		}
	}
	return nil
}

func validateSettings(field string, settings []Setting) error {
	seen := map[string]bool{}
	for _, s := range settings {
		if strings.TrimSpace(s.Key) == "" || seen[s.Key] {
			return refuse(field, "each setting key is named once")
		}
		seen[s.Key] = true
	}
	return nil
}

func validateProvenance(all map[string]Provenance) error {
	for field, pv := range all {
		if !slices.Contains(fieldNames, field) {
			return refuse("provenance", "%q is not a profile field", field)
		}
		if pv.Mark == "" {
			return refuse("provenance", "%s has no mark", field)
		}
		if err := oneOf("provenance", pv.Mark, MarkFound, MarkInferred, MarkNothingFound); err != nil {
			return err
		}
		if pv.Mark == MarkFound && len(pv.Evidence) == 0 {
			return refuse("provenance", "%s is marked found with no evidence", field)
		}
		if pv.Mark == MarkNothingFound && len(pv.Evidence) > 0 {
			return refuse("provenance", "%s is marked nothing found but has evidence", field)
		}
		for _, e := range pv.Evidence {
			// The files are read again later, so a record must not point outside the repository.
			if e.File == "" || path.IsAbs(e.File) || path.Clean(e.File) != e.File || e.File == ".." || strings.HasPrefix(e.File, "../") {
				return refuse("provenance", "%s: evidence file must be a path inside the repository", field)
			}
			if e.FileHash == "" || e.Line < 0 {
				return refuse("provenance", "%s: evidence needs the file's hash and a line of 0 or more", field)
			}
		}
	}
	return nil
}
