package skills

import "embed"

// MoteSkillFS bundles the canonical Mote Agent Skill (`mote/SKILL.md` and
// `mote/references/*`) directly inside every Mote binary (desktop & standalone CLI).
//
//go:embed all:mote
var MoteSkillFS embed.FS
