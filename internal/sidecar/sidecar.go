// Package sidecar sérialise la réponse OCR normalisée d'un document en un
// fichier .ocr.json (structure définie par l'outil, découplée de l'API).
package sidecar

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"

	"pachadata.com/pdf2md/v2/internal/ocr"
)

type doc struct {
	Pages        []ocr.Page `json:"pages"`
	PageCount    int        `json:"page_count"`
	Model        string     `json:"model"`
	SourceSHA256 string     `json:"source_sha256"`
}

// JSON construit les octets du sidecar normalisé pour un document.
func JSON(res ocr.Result, model, sourcePath string) ([]byte, error) {
	sum, err := sha256File(sourcePath)
	if err != nil {
		return nil, err
	}
	pages := res.Pages
	if pages == nil {
		pages = []ocr.Page{}
	}
	d := doc{Pages: pages, PageCount: res.PageCount, Model: model, SourceSHA256: sum}
	return json.MarshalIndent(d, "", "  ")
}

func sha256File(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("lecture de %s : %w", path, err)
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}
