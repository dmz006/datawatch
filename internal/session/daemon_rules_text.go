// The texts the daemon writes into a project's rules file, given exactly so
// that the protected-paths check can tell them from text someone else put
// under the same markers or headings.
package session

import (
	"strings"

	"github.com/dmz006/datawatch/internal/platformcontext"
)

// FixedRulesFileText returns the daemon's rules-file blocks that are the same
// for every session: the RTK block, the cross-session rule and the memory
// section.
func FixedRulesFileText() []string {
	return []string{rtkInstructions(), crossSessionCommunicationRule(), memoryInstructions()}
}

// RulesFileTextFor returns the block that depends on the configuration: the
// platform context block with the operator's note. It is the same for every folder.
func (m *Manager) RulesFileTextFor(string) []string {
	if m == nil || m.cfg == nil {
		return nil
	}
	var out []string
	if note := strings.TrimSpace(m.cfg.PlatformContext.Note); note != "" {
		out = append(out, platformcontext.Block(m.cfg.PlatformContext.AppendNote(platformcontext.PlatformContext), platformcontext.PlatformContextVersion))
	}
	return out
}
