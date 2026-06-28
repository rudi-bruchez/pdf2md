// Package sidecar sérialise la réponse OCR normalisée d'un document en un
// fichier .ocr.json (structure définie par l'outil, découplée de l'API).
package sidecar

import (
	"bytes"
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

// JSON construit les octets du sidecar normalisé pour un document. Le hash
// source est réutilisé depuis res.SourceSHA256 s'il est fourni (chemin sync),
// sinon le fichier est relu (chemin batch).
func JSON(res ocr.Result, model, sourcePath string) ([]byte, error) {
	sum := res.SourceSHA256
	if sum == "" {
		var err error
		sum, err = sha256File(sourcePath)
		if err != nil {
			return nil, err
		}
	}
	pages := res.Pages
	if pages == nil {
		pages = []ocr.Page{}
	}
	d := doc{Pages: pages, PageCount: res.PageCount, Model: model, SourceSHA256: sum}
	return encodeNoHTMLEscape(d)
}

// encodeNoHTMLEscape sérialise en JSON indenté sans échapper <, > et & (le
// markdown OCR doit rester lisible). Encoder.Encode ajoute un saut de ligne final.
func encodeNoHTMLEscape(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func sha256File(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("lecture de %s : %w", path, err)
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}
