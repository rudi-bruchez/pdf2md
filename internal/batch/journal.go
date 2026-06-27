// Package batch gère la planification des lots et le journal transitoire des
// jobs batch en vol (le seul état non reconstructible).
package batch

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"pachadata.com/pdf2md/v2/internal/atomic"
	"pachadata.com/pdf2md/v2/internal/ocr"
)

// Journal décrit les jobs batch soumis mais pas encore consommés.
type Journal struct {
	ToolVersion string            `json:"tool_version"`
	Model       string            `json:"model"`
	BaseURL     string            `json:"base_url,omitempty"`
	Jobs        []ocr.BatchHandle `json:"jobs"`
}

// JournalPath renvoie le chemin du journal sous root.
func JournalPath(root string) string {
	return filepath.Join(root, ".pdf2md", "inflight.json")
}

// Save écrit le journal de façon atomique, en créant .pdf2md/ au besoin.
func Save(root string, j Journal) error {
	dir := filepath.Join(root, ".pdf2md")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("création de %s : %w", dir, err)
	}
	data, err := json.MarshalIndent(j, "", "  ")
	if err != nil {
		return fmt.Errorf("encodage du journal : %w", err)
	}
	return atomic.WriteFile(JournalPath(root), data, 0o644)
}

// Load lit le journal. Le booléen est faux si le fichier n'existe pas.
func Load(root string) (Journal, bool, error) {
	data, err := os.ReadFile(JournalPath(root))
	if errors.Is(err, fs.ErrNotExist) {
		return Journal{}, false, nil
	}
	if err != nil {
		return Journal{}, false, fmt.Errorf("lecture du journal : %w", err)
	}
	var j Journal
	if err := json.Unmarshal(data, &j); err != nil {
		return Journal{}, false, fmt.Errorf("décodage du journal : %w", err)
	}
	return j, true, nil
}

// Remove supprime le journal. Absence = pas d'erreur.
func Remove(root string) error {
	err := os.Remove(JournalPath(root))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("suppression du journal : %w", err)
	}
	return nil
}
