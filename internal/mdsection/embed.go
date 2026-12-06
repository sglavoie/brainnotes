package mdsection

// The limits on `![[Note]]` embeds. The browser renders an embed past one of
// them as a link, and the language server reports the same embeds as
// diagnostics, so both read them from here.
const (
	// EmbedMaxDepth bounds nesting: a page embeds a note that embeds a note
	// that embeds a note, and the fourth level shows as a link.
	EmbedMaxDepth = 3
	// EmbedMaxPerPage bounds the total number of embeds expanded for one
	// page, across every level, so fan-out cannot multiply into the thousands.
	EmbedMaxPerPage = 64
	// EmbedMaxSourceBytes refuses to inline a body or section larger than
	// this; such a note is better read on its own page.
	EmbedMaxSourceBytes = 256 * 1024
)
