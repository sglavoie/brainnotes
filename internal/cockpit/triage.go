package cockpit

import "strings"

// DeadEndProperty is the reserved frontmatter key query.DeadEnd reads: a note
// holding dead_end: false is an intentional terminal note, so the dead-end
// rule skips it. The exempt-dead-end triage action sets it.
const DeadEndProperty = "dead_end"

// LongTailProperty returns the property a long-tail task flags, read from its
// affected notes' "frontmatter.<property>" locations. It reports false for any
// other task, or one whose affected notes disagree on the property, so a
// cleanup never removes a key the task did not name.
func LongTailProperty(task Task) (string, bool) {
	if task.Kind != RuleLongTailValue || len(task.Affected) == 0 {
		return "", false
	}
	property := ""
	for _, affected := range task.Affected {
		location := strings.TrimSpace(affected.Location)
		candidate := strings.TrimSpace(strings.TrimPrefix(location, "frontmatter."))
		if candidate == "" || candidate == location {
			return "", false
		}
		if property == "" {
			property = candidate
			continue
		}
		if candidate != property {
			return "", false
		}
	}
	return property, property != ""
}
