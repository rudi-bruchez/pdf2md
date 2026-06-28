package ocr

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"
)

func init() {
	Register("local", newLocal)
}

// Substituables dans les tests pour simuler lit sans l'installer.
var (
	execCommand = exec.CommandContext
	lookPath    = exec.LookPath
)

// local est le backend OCR hors-ligne : il délègue au binaire lit (liteparse,
// Tesseract). Repris de pinakes/internal/convert (OCR, OCRAvailable).
type local struct{}

func newLocal(cfg Config) (Backend, error) {
	if _, err := lookPath("lit"); err != nil {
		return nil, fmt.Errorf("backend local : binaire lit (liteparse) absent du PATH : %w", err)
	}
	return &local{}, nil
}

// Convert transcrit un PDF via lit puis nettoie le texte brut (sauf --raw).
func (l *local) Convert(ctx context.Context, path string, opt Options) (Result, error) {
	lang := opt.Lang
	if lang == "" {
		lang = "fra"
	}
	out, err := runLit(ctx, path, lang)
	if err != nil {
		return Result{}, err
	}
	count := nbPages(out)
	if opt.Raw {
		return Result{Markdown: string(out), PageCount: count}, nil
	}
	return Result{Markdown: string(cleanPDFText(out)), PageCount: count}, nil
}

// runLit exécute lit et capture stdout. Erreur enveloppée avec stderr.
func runLit(ctx context.Context, path, lang string) ([]byte, error) {
	var stdout, stderr bytes.Buffer
	cmd := execCommand(ctx, "lit", "parse", path, "--format", "text", "--ocr-language", lang, "-q")
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("lit parse : %w (%s)", err, strings.TrimSpace(stderr.String()))
	}
	return stdout.Bytes(), nil
}

// nbPages compte les pages d'une sortie lit (sections séparées par le form-feed).
// Une sortie vide ou blanche compte 0 page.
func nbPages(raw []byte) int {
	if len(bytes.TrimSpace(raw)) == 0 {
		return 0
	}
	return strings.Count(string(raw), "\f") + 1
}
