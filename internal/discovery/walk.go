// Package discovery parcourt récursivement un répertoire pour trouver les PDF
// et décide lesquels ont besoin d'être (re)traités selon une règle mtime.
package discovery

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Options pilote le parcours.
type Options struct {
	ExcludeGlobs  []string
	IncludeHidden bool
	// FollowSymlinks inclut les fichiers PDF accessibles via un lien symbolique.
	// En P0, ce flag ne concerne que les fichiers symlinkés ; filepath.WalkDir
	// ne descend pas dans les répertoires symlinkés, donc le suivi de
	// répertoires-symlinks n'est pas implémenté.
	FollowSymlinks bool
}

// Walk renvoie les chemins absolus des *.pdf sous root, triés.
func Walk(root string, opt Options) ([]string, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("chemin absolu de %s : %w", root, err)
	}
	for _, g := range opt.ExcludeGlobs {
		if _, err := filepath.Match(g, ""); err != nil {
			return nil, fmt.Errorf("motif --exclude-glob invalide %q : %w", g, err)
		}
	}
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
		rel, _ := filepath.Rel(absRoot, path)
		if excluded(rel, opt.ExcludeGlobs) {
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

// excluded indique si path doit être ignoré selon globs.
// Les motifs sont comparés au chemin relatif à la racine de scan et au nom de
// base. filepath.Match ne traverse pas les séparateurs /, donc un motif comme
// sous/dossier/* cible un sous-chemin précis sans correspondre à d'autres niveaux.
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

// stripExt retire l'extension d'un chemin.
func stripExt(p string) string {
	return strings.TrimSuffix(p, filepath.Ext(p))
}

// MarkdownPath renvoie le chemin du .md voisin d'un PDF.
func MarkdownPath(pdfPath string) string {
	return stripExt(pdfPath) + ".md"
}

// SidecarPath renvoie le chemin du sidecar .ocr.json voisin d'un PDF.
func SidecarPath(pdfPath string) string {
	return stripExt(pdfPath) + ".ocr.json"
}

// ErrorPath renvoie le chemin du fichier de diagnostic .ocr.err.txt voisin d'un PDF.
func ErrorPath(pdfPath string) string {
	return stripExt(pdfPath) + ".ocr.err.txt"
}

// NeedsProcessing applique la règle make : à traiter sauf si le .md voisin
// existe, est non vide, et n'est pas plus ancien que le PDF.
func NeedsProcessing(pdfPath string) (bool, error) {
	md := MarkdownPath(pdfPath)
	mdInfo, err := os.Stat(md)
	if errors.Is(err, fs.ErrNotExist) {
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
