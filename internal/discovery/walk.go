// Package discovery parcourt récursivement un répertoire pour trouver les PDF
// et décide lesquels ont besoin d'être (re)traités selon une règle mtime.
package discovery

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Options pilote le parcours.
type Options struct {
	ExcludeGlobs   []string
	IncludeHidden  bool
	FollowSymlinks bool
}

// Walk renvoie les chemins absolus des *.pdf sous root, triés.
func Walk(root string, opt Options) ([]string, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("chemin absolu de %s : %w", root, err)
	}
	parentRoot := filepath.Dir(absRoot)
	var found []string
	err = filepath.WalkDir(absRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if !opt.IncludeHidden && path != absRoot && strings.HasPrefix(name, ".") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 && !opt.FollowSymlinks {
			return nil
		}
		if !strings.EqualFold(filepath.Ext(name), ".pdf") {
			return nil
		}
		relPath, _ := filepath.Rel(parentRoot, path)
		if excluded(relPath, opt.ExcludeGlobs) {
			return nil
		}
		found = append(found, path)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("parcours de %s : %w", absRoot, err)
	}
	sort.Strings(found)
	return found, nil
}

func excluded(path string, globs []string) bool {
	for _, g := range globs {
		if ok, _ := filepath.Match(g, path); ok {
			return true
		}
		if ok, _ := filepath.Match(g, filepath.Base(path)); ok {
			return true
		}
	}
	return false
}

// MarkdownPath renvoie le chemin du .md voisin d'un PDF.
func MarkdownPath(pdfPath string) string {
	return strings.TrimSuffix(pdfPath, filepath.Ext(pdfPath)) + ".md"
}

// NeedsProcessing applique la règle make : à traiter sauf si le .md voisin
// existe, est non vide, et n'est pas plus ancien que le PDF.
func NeedsProcessing(pdfPath string) (bool, error) {
	md := MarkdownPath(pdfPath)
	mdInfo, err := os.Stat(md)
	if os.IsNotExist(err) {
		return true, nil
	}
	if err != nil {
		return false, fmt.Errorf("stat %s : %w", md, err)
	}
	if mdInfo.Size() == 0 {
		return true, nil
	}
	pdfInfo, err := os.Stat(pdfPath)
	if err != nil {
		return false, fmt.Errorf("stat %s : %w", pdfPath, err)
	}
	return mdInfo.ModTime().Before(pdfInfo.ModTime()), nil
}
