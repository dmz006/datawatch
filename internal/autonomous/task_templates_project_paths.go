package autonomous

import (
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/dmz006/datawatch/internal/config"
)

type skippedTaskTemplate struct {
	id      string
	missing string
}

func templatesMissingTheirFiles(templates []config.TaskTemplateDef, projectDir string, cfg *config.Config) []skippedTaskTemplate {
	dir := strings.TrimSpace(projectDir)
	// A folder this machine cannot see says nothing about what the project has.
	if !folderExists(dir) {
		return nil
	}
	var out []skippedTaskTemplate
	for _, def := range templates {
		id := strings.TrimSpace(def.ID)
		if id == TemplateFinalGate || def.Kind == TaskKindFinalGate || def.Kind == "note" {
			continue
		}
		entries := append(splitTemplateFiles(def.Files), templateFileScopes(cfg, id)...)
		if missing := missingTemplatePath(dir, entries); missing != "" {
			out = append(out, skippedTaskTemplate{id: id, missing: missing})
		}
	}
	return out
}

func templateFileScopes(cfg *config.Config, id string) []string {
	if cfg != nil {
		for _, op := range cfg.Autonomous.TaskTemplates.Templates {
			// An operator template replaces the built-in whole, scopes included.
			if strings.TrimSpace(op.ID) == id {
				return nil
			}
		}
	}
	return builtInTaskTemplateScopes[id]
}

// missingTemplatePath returns the first fixed path the entries name when the
// project has none of them, and "" otherwise.
func missingTemplatePath(dir string, entries []string) string {
	first := ""
	for _, entry := range entries {
		fixed, cut := entry, false
		if i := strings.IndexAny(entry, "{*?["); i >= 0 {
			slash := strings.LastIndex(entry[:i], "/")
			if slash < 0 {
				continue
			}
			fixed, cut = entry[:slash], true
		}
		local := filepath.FromSlash(fixed)
		if !filepath.IsLocal(local) {
			continue
		}
		parent := filepath.Dir(local)
		var present bool
		switch {
		case cut:
			present = folderExists(filepath.Join(dir, local))
		// The root always exists, so it cannot stand in for a missing root file.
		case parent == ".":
			present = pathExists(filepath.Join(dir, local))
		default:
			present = folderExists(filepath.Join(dir, parent))
		}
		if present {
			return ""
		}
		if first == "" {
			first = fixed
		}
	}
	return first
}

func folderExists(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.IsDir()
}

func (m *Manager) logTaskTemplatesMissingTheirFiles(prd *PRD) {
	cfg := m.decomposeLintTemplateCfg()
	if !taskTemplatesEnabledForProject(cfg, prd.ProjectDir) {
		return
	}
	for _, s := range templatesMissingTheirFiles(EffectiveTaskTemplates(cfg), prd.ProjectDir, cfg) {
		if cfg.Autonomous.EffectiveTaskTemplateMode(s.id) == config.TaskTemplateModeOff {
			continue
		}
		if s.id == TemplateDocsSet && IsMergeOnlySpec(prd.Spec) {
			continue
		}
		log.Printf("[autonomous] prd=%s task template %s skipped: the project has no %s", prd.ID, s.id, s.missing)
	}
}
