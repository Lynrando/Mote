package skills

import "embed"

// BuiltinSkillVersion tracks the canonical schema/content revision of Mote's bundled Agent Skills.
const BuiltinSkillVersion = "2026.12.1"

// MoteSkillFS bundles Mote's canonical Agent Skills (`mote`, `mote-inbox-organizer`,
// `mote-workspace-lint`, and `mote-agent-memory`) directly inside every Mote binary.
//
//go:embed all:mote all:mote-inbox-organizer all:mote-workspace-lint all:mote-agent-memory
var MoteSkillFS embed.FS

// BuiltinSkillSlugs returns the ordered canonical slugs of all bundled Mote skills.
func BuiltinSkillSlugs() []string {
	return []string{
		"mote",
		"mote-inbox-organizer",
		"mote-workspace-lint",
		"mote-agent-memory",
	}
}
