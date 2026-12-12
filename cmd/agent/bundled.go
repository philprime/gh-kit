package agent

import _ "embed"

type skill struct {
	name        string
	description string
	content     string
}

//go:embed skills/gh-kit/SKILL.md
var kitSkill string

//go:embed skills/gh-kit-repo-file/SKILL.md
var repoFileSkill string

var bundled = []skill{{
	name:        "gh-kit",
	description: "Use gh kit for GitHub repository files, pull request comments, workflow cancellation, and CI job logs.",
	content:     kitSkill,
}, {
	name:        "gh-kit-repo-file",
	description: "Read raw GitHub repository files at a branch, tag, or commit without cloning.",
	content:     repoFileSkill,
}}

func findSkill(name string) (skill, bool) {
	for _, s := range bundled {
		if s.name == name {
			return s, true
		}
	}
	return skill{}, false
}
