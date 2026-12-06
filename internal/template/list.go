package template

import (
	"errors"
	"path/filepath"
	"sort"
	"strings"

	"github.com/sglavoie/brainnotes/internal/config"
)

// List names every template Find can resolve, each spelled as `bn new`
// accepts it: the file name without the configured default extension. A
// vault without a templates folder has none.
func List(cfg *config.Config) ([]string, error) {
	if cfg == nil {
		return nil, errors.New("template: nil config")
	}
	_, entries, err := readTemplatesDir(cfg)
	if err != nil {
		var missing *templatesDirMissingError
		if errors.As(err, &missing) {
			return nil, nil
		}
		return nil, err
	}
	ext := normalizeDefaultExtension(cfg.Templates.DefaultExtension)
	var out []string
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || strings.HasPrefix(name, ".") {
			continue
		}
		if ext != "" && equalFoldCanonical(filepath.Ext(name), ext) {
			name = strings.TrimSuffix(name, filepath.Ext(name))
		}
		out = append(out, name)
	}
	sort.Strings(out)
	return out, nil
}
