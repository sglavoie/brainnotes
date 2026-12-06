package vaultfixture

// FilingConfig is the brainnotes.toml for FilingFiles: Home.md is the Home
// note and type: hub marks a hub.
const FilingConfig = `[home]
note = "Home.md"

[cockpit]
hub_type_values = ["hub"]
`

// FilingFiles is a small vault for Home reachability parity tests. Home links
// an area and a category; notes reach hubs through hub properties and body
// links in both directions; a person note is reachable only through an
// ordinary note, so it stays unfiled. FilingUnfiled lists the expected
// triage candidates.
func FilingFiles() map[string]string {
	return map[string]string{
		"Home.md":                 "# Home\n\n- [[Career]]\n- [[Books]]\n",
		"Career.md":               "---\ntype: hub\n---\n# Career\n",
		"Books.md":                "# Books\n\nSee also [[Reading List]].\n",
		"OAuth 2.0 Simplified.md": "---\ncategories:\n  - \"[[Books]]\"\n---\nBy [[Aaron Parecki]].\n",
		"Aaron Parecki.md":        "Wrote [[OAuth 2.0 Simplified]].\n",
		"Reading List.md":         "Books to read.\n",
		"Promotion.md":            "Notes for [[Career]].\n",
		"Threads/Chat.md":         "loose\n",
		"Loose.md":                "No links at all.\n",
	}
}

// FilingUnfiled is the triage queue FilingFiles must produce, by title.
var FilingUnfiled = []string{"Aaron Parecki", "Loose"}
