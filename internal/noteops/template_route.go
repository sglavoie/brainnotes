package noteops

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/sglavoie/brainnotes/internal/config"
	"github.com/sglavoie/brainnotes/internal/template"
)

// TodayNotePath locates the daily note without creating its folder or file.
func TodayNotePath(cfg *config.Config, templateName string, day time.Time) (string, bool, error) {
	templatePath, err := template.Find(cfg, templateName)
	if err != nil {
		return "", false, fmt.Errorf("today: %w; create a %q template or name another with --template", err, templateName)
	}
	dest, err := TemplateDestination(cfg, templatePath, "")
	if err != nil {
		return "", false, err
	}
	path := filepath.Join(dest, day.Format(time.DateOnly)+template.DefaultExtension(cfg.Templates.DefaultExtension))
	_, err = os.Stat(path)
	if err != nil && !os.IsNotExist(err) {
		return "", false, fmt.Errorf("today: stat %q: %w", path, err)
	}
	return path, err == nil, nil
}

// TemplateDestination picks the destination folder using the documented precedence:
// explicit --folder > cfg.New.Routes[template] > vault root.
func TemplateDestination(cfg *config.Config, resolvedTemplatePath, folderFlag string) (string, error) {
	switch {
	case folderFlag != "":
		return resolveNewDestFolder(cfg.Vault, folderFlag, "new: --folder")
	case cfg.New.Routes != nil:
		if dest, ok, err := routeForTemplate(cfg, cfg.New.Routes, resolvedTemplatePath); err != nil {
			return "", err
		} else if ok {
			return dest, nil
		}
		return cfg.Vault, nil
	default:
		return cfg.Vault, nil
	}
}

// routeMatch is one [new.routes] entry whose template name resolves to the same
// template file the command is rendering. rawDest is kept alongside the resolved
// one so a conflict is reported in the words the user wrote in the config.
type routeMatch struct {
	name         string
	rawDest      string
	resolvedDest string
}

func routeForTemplate(cfg *config.Config, routes map[string]string, resolvedTemplatePath string) (string, bool, error) {
	resolvedTemplatePath = filepath.Clean(resolvedTemplatePath)
	matches, err := matchingTemplateRoutes(cfg, routes, resolvedTemplatePath)
	if err != nil {
		return "", false, err
	}
	if len(matches) == 0 {
		return "", false, nil
	}
	canonicalDest := matches[0].resolvedDest
	for _, match := range matches[1:] {
		if sameNewRouteDestination(cfg.Vault, resolvedTemplatePath, canonicalDest, match.resolvedDest) {
			continue
		}
		return "", false, conflictingRoutesError(cfg, resolvedTemplatePath, matches)
	}
	return canonicalDest, true, nil
}

// matchingTemplateRoutes returns every route naming the same template file, in
// route-name order so the first match is deterministic. A route naming a
// template that no longer resolves is skipped rather than refused: it routes
// nothing, and `bn new` already reports an unresolvable template by name.
func matchingTemplateRoutes(cfg *config.Config, routes map[string]string, resolvedTemplatePath string) ([]routeMatch, error) {
	names := make([]string, 0, len(routes))
	for name := range routes {
		names = append(names, name)
	}
	sort.Strings(names)

	var matches []routeMatch
	for _, name := range names {
		dest := routes[name]
		if dest == "" {
			continue
		}
		matchedPath, err := template.Find(cfg, name)
		if err != nil {
			continue
		}
		if filepath.Clean(matchedPath) != resolvedTemplatePath {
			continue
		}
		resolvedDest, err := resolveNewDestFolder(cfg.Vault, dest, fmt.Sprintf("new: route for %q", name))
		if err != nil {
			return nil, err
		}
		matches = append(matches, routeMatch{name: name, rawDest: dest, resolvedDest: resolvedDest})
	}
	return matches, nil
}

// conflictingRoutesError names every route involved, not just the two that
// disagreed, so the config edit that fixes it is visible from the message.
func conflictingRoutesError(cfg *config.Config, resolvedTemplatePath string, matches []routeMatch) error {
	parts := make([]string, 0, len(matches))
	for _, m := range matches {
		parts = append(parts, fmt.Sprintf("%q -> %q", m.name, m.rawDest))
	}
	return fmt.Errorf("new: conflicting routes for resolved template %q: %s",
		describeNewResolvedTemplate(cfg.Vault, resolvedTemplatePath), strings.Join(parts, ", "))
}

func sameNewRouteDestination(vaultRoot, probePath, a, b string) bool {
	a = filepath.Clean(a)
	b = filepath.Clean(b)
	if a == b {
		return true
	}
	if infoA, err := os.Stat(a); err == nil {
		if infoB, err := os.Stat(b); err == nil && os.SameFile(infoA, infoB) {
			return true
		}
	}
	if !pathUsesCaseInsensitiveLookup(probePath) && !pathUsesCaseInsensitiveLookup(vaultRoot) {
		return false
	}
	relA, err := filepath.Rel(vaultRoot, a)
	if err != nil {
		return false
	}
	relB, err := filepath.Rel(vaultRoot, b)
	if err != nil {
		return false
	}
	return strings.EqualFold(filepath.ToSlash(relA), filepath.ToSlash(relB))
}

func pathUsesCaseInsensitiveLookup(probePath string) bool {
	for current := filepath.Clean(probePath); ; {
		info, err := os.Stat(current)
		if err == nil {
			alt := toggleCaseProbePath(current)
			if alt != current {
				altInfo, altErr := os.Stat(alt)
				switch {
				case altErr == nil:
					return os.SameFile(info, altInfo)
				case os.IsNotExist(altErr):
					return false
				}
			}
		}
		parent := filepath.Dir(current)
		if parent == current {
			return false
		}
		current = parent
	}
}

func toggleCaseProbePath(path string) string {
	for i := len(path) - 1; i >= 0; i-- {
		switch c := path[i]; {
		case 'a' <= c && c <= 'z':
			return path[:i] + string(c-'a'+'A') + path[i+1:]
		case 'A' <= c && c <= 'Z':
			return path[:i] + string(c-'A'+'a') + path[i+1:]
		}
	}
	return path
}

func describeNewResolvedTemplate(vaultRoot, templatePath string) string {
	rel, err := filepath.Rel(vaultRoot, templatePath)
	if err != nil {
		return templatePath
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return templatePath
	}
	return filepath.ToSlash(rel)
}
