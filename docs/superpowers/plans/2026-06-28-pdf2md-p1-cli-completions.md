# pdf2md P1 CLI completions Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Finish the half-built P1 CLI surface: finalize `--pages`, add `--log-format text|json`, add `--write-sidecar-json` (normalized `.ocr.json`), and write `.ocr.err.txt` next to a failed document in scan mode.

**Architecture:** Extend `ocr.Result` to carry per-page data (populated in the one shared `resultFromOCR`, covering both sync and batch), add a small `internal/sidecar` package that builds the normalized JSON with a source SHA-256, and wire the new flags and the sidecar/error-file writes into `cmd/pdf2md`. The `slog` handler is selected from `--log-format` at startup.

**Tech Stack:** Go 1.26 stdlib only (`log/slog`, `crypto/sha256`, `encoding/json`, `encoding/hex`, `os`, `io/fs`, `errors`).

## Global Constraints

- Go 1.26.2 toolchain; module `pachadata.com/pdf2md/v2`.
- Stdlib only. No new third-party dependencies.
- Go idiomatic: errors wrapped with `fmt.Errorf("…: %w", err)`; `context.Context` first parameter where present; only `main` calls `os.Exit`.
- Comments and user-facing strings in French, matching existing packages.
- File writes are atomic (`internal/atomic.WriteFile`).
- Never log the API key, the base64 PDF payload, or full document text. The `.ocr.err.txt` carries only the error message and the source path; the `.ocr.json` sidecar is opt-in (it may contain document content).
- `--write-sidecar-json` is off by default. `--log-format` defaults to `text`; an unknown value is an error (exit 1).
- `--pages` applies to single-file mode only (a page range over heterogeneous PDFs is meaningless); it is not added to scan mode.
- The normalized sidecar shape is `{"pages":[{"index":N,"markdown":"…"}],"page_count":N,"model":"…","source_sha256":"…"}`.

---

## File Structure

- `internal/ocr/ocr.go` — add the `Page` type; extend `Result` (rename count `Pages int` → `PageCount int`, add `Pages []Page`).
- `internal/ocr/mistral.go` — `resultFromOCR` populates `Result.Pages` and `PageCount` (covers both `Convert` and `parseBatchOutput`).
- `internal/ocr/mistral_test.go` — update the one `res.Pages` (count) assertion to `res.PageCount`; assert the per-page slice.
- `internal/discovery/walk.go` — add `SidecarPath` and `ErrorPath` sibling-path helpers (mirrors `MarkdownPath`).
- `internal/sidecar/sidecar.go` (new) — `JSON(res, model, sourcePath)` builds the normalized bytes with a source SHA-256.
- `cmd/pdf2md/main.go` — new `logFormat`/`writeSidecar` options and flags; `newLogHandler`/`setupLogger`; sidecar and `.ocr.err.txt` writes in `runFile` and `writeResults`; `--pages` help text.

---

## Task 1: Extend `ocr.Result` with per-page data

**Files:**
- Modify: `internal/ocr/ocr.go`
- Modify: `internal/ocr/mistral.go`
- Modify: `internal/ocr/mistral_test.go`

**Interfaces:**
- Consumes: existing `ocrResponse`/`ocrPage` (parsed OCR response).
- Produces:
  - `type Page struct { Index int; Markdown string }` (JSON-tagged `index`, `markdown`).
  - `Result{ Markdown string; PageCount int; Pages []Page }` — the count field is renamed from `Pages` to `PageCount`; `Pages` now holds per-page markdown sorted by index.
  - `resultFromOCR` populates all three fields.

- [ ] **Step 1: Update the failing test**

In `internal/ocr/mistral_test.go`, find the assertion in `TestMistralConvert`:

```go
	if res.Pages != 2 {
		t.Errorf("Pages = %d, attendu 2", res.Pages)
	}
```

Replace it with a `PageCount` check plus a per-page slice check:

```go
	if res.PageCount != 2 {
		t.Errorf("PageCount = %d, attendu 2", res.PageCount)
	}
	if len(res.Pages) != 2 || res.Pages[0].Markdown != "page un" || res.Pages[1].Markdown != "page deux" {
		t.Errorf("Pages = %+v", res.Pages)
	}
```

- [ ] **Step 2: Run the test to verify it fails**

Run: `go test ./internal/ocr/ -run TestMistralConvert`
Expected: FAIL (build error: `res.PageCount` undefined, `res.Pages` is `int` not a slice).

- [ ] **Step 3: Extend `Result` and `Page`**

In `internal/ocr/ocr.go`, replace the `Result` type:

```go
// Page est le markdown OCR d'une page, repéré par son index.
type Page struct {
	Index    int    `json:"index"`
	Markdown string `json:"markdown"`
}

// Result est la sortie OCR d'un document : markdown fusionné, nombre de pages,
// et le markdown par page (pour un éventuel sidecar).
type Result struct {
	Markdown  string
	PageCount int
	Pages     []Page
}
```

- [ ] **Step 4: Populate `Pages` in `resultFromOCR`**

In `internal/ocr/mistral.go`, replace `resultFromOCR`:

```go
// resultFromOCR fusionne les pages dans l'ordre d'index et conserve le détail
// par page.
func resultFromOCR(resp ocrResponse) Result {
	sort.Slice(resp.Pages, func(i, j int) bool { return resp.Pages[i].Index < resp.Pages[j].Index })
	parts := make([]string, 0, len(resp.Pages))
	pages := make([]Page, 0, len(resp.Pages))
	for _, p := range resp.Pages {
		parts = append(parts, p.Markdown)
		pages = append(pages, Page{Index: p.Index, Markdown: p.Markdown})
	}
	count := resp.UsageInfo.PagesProcessed
	if count == 0 {
		count = len(resp.Pages)
	}
	return Result{Markdown: strings.Join(parts, "\n\n"), PageCount: count, Pages: pages}
}
```

- [ ] **Step 5: Run the suite to verify it passes**

Run: `go test ./internal/ocr/ && go vet ./internal/ocr/ && go build ./...`
Expected: PASS, vet clean, build clean. (Only `mistral_test.go:47` read `Result.Pages` as a count; no other consumer references it.)

- [ ] **Step 6: Commit**

```bash
git add internal/ocr/ocr.go internal/ocr/mistral.go internal/ocr/mistral_test.go
git commit -m "internal/ocr : Result porte le markdown par page (Pages []Page, PageCount)"
```

---

## Task 2: Finalize `--pages`

**Files:**
- Modify: `cmd/pdf2md/main.go`
- Modify: `internal/ocr/ocr.go`
- Test: `internal/ocr/mistral_test.go`

**Interfaces:**
- Consumes: existing `ocrRequestBody(documentURL string, opt Options) map[string]any`.
- Produces: no new symbols; `--pages` help text is finalized and the request-body behavior is covered by a test.

- [ ] **Step 1: Write the failing test**

Add to `internal/ocr/mistral_test.go`:

```go
func TestOCRRequestBodyPages(t *testing.T) {
	withPages := ocrRequestBody("data:application/pdf;base64,AAA", Options{Pages: "1-3"})
	if withPages["pages"] != "1-3" {
		t.Errorf("pages = %v, attendu \"1-3\"", withPages["pages"])
	}
	noPages := ocrRequestBody("data:application/pdf;base64,AAA", Options{})
	if _, present := noPages["pages"]; present {
		t.Error("pages ne devrait pas être présent quand la valeur est vide")
	}
}
```

- [ ] **Step 2: Run the test to verify it fails or passes**

Run: `go test ./internal/ocr/ -run TestOCRRequestBodyPages`
Expected: PASS already (the request-body code already conditionally sets `pages`). This test locks the behavior in; if it unexpectedly fails, the request body changed and must be restored. Treat a PASS here as the RED-equivalent gate being satisfied by existing correct code (this task is finalization, not new behavior).

- [ ] **Step 3: Finalize the help text and comment**

In `cmd/pdf2md/main.go`, find the `--pages` flag registration in `parseFileFlags`:

```go
	fs.StringVar(&opt.pages, "pages", "", "sous-ensemble de pages (P1)")
```

Replace with:

```go
	fs.StringVar(&opt.pages, "pages", "", "sous-ensemble de pages (ex. 1-10, 3, 5-) ; mode fichier unique")
```

In `internal/ocr/ocr.go`, update the `Options.Pages` comment:

```go
	Pages         string // sous-ensemble de pages (ex. 1-10) ; mode fichier unique
```

- [ ] **Step 4: Run the suite**

Run: `go test ./... && go vet ./... && go build ./...`
Expected: all PASS.

- [ ] **Step 5: Commit**

```bash
git add cmd/pdf2md/main.go internal/ocr/ocr.go internal/ocr/mistral_test.go
git commit -m "cmd/pdf2md, internal/ocr : finalise --pages (libellé + test du corps de requête)"
```

---

## Task 3: `--log-format text|json`

**Files:**
- Modify: `cmd/pdf2md/main.go`
- Test: `cmd/pdf2md/main_test.go`

**Interfaces:**
- Consumes: nothing new.
- Produces:
  - `func newLogHandler(format string, w io.Writer) (slog.Handler, error)` — `text`/empty → `*slog.TextHandler`, `json` → `*slog.JSONHandler`, anything else → error.
  - `func setupLogger(format string) error` — sets the default `slog` logger to a handler on `os.Stderr`, or returns an error.
  - `options` gains `logFormat string`; both flag parsers register `--log-format` (default `text`); `dispatch` calls `setupLogger` after parsing.

- [ ] **Step 1: Write the failing test**

Add to `cmd/pdf2md/main_test.go`:

```go
func TestNewLogHandler(t *testing.T) {
	h, err := newLogHandler("text", io.Discard)
	if err != nil {
		t.Fatalf("text: %v", err)
	}
	if _, ok := h.(*slog.TextHandler); !ok {
		t.Errorf("text -> %T, attendu *slog.TextHandler", h)
	}
	h, err = newLogHandler("json", io.Discard)
	if err != nil {
		t.Fatalf("json: %v", err)
	}
	if _, ok := h.(*slog.JSONHandler); !ok {
		t.Errorf("json -> %T, attendu *slog.JSONHandler", h)
	}
	if _, err := newLogHandler("xml", io.Discard); err == nil {
		t.Error("une valeur inconnue devrait renvoyer une erreur")
	}
}
```

Add `"io"`, `"log/slog"` to the test import block if not already present.

- [ ] **Step 2: Run the test to verify it fails**

Run: `go test ./cmd/pdf2md/ -run TestNewLogHandler`
Expected: FAIL (build error: `undefined: newLogHandler`).

- [ ] **Step 3: Implement the handler selection and wiring**

In `cmd/pdf2md/main.go`, add `logFormat` to the `options` struct (after `tableFormat`):

```go
	logFormat   string // text | json (défaut text)
```

Add the two helpers (imports needed: `"io"`; `"log/slog"` is already imported):

```go
// newLogHandler choisit le handler slog selon le format demandé.
func newLogHandler(format string, w io.Writer) (slog.Handler, error) {
	switch format {
	case "", "text":
		return slog.NewTextHandler(w, nil), nil
	case "json":
		return slog.NewJSONHandler(w, nil), nil
	default:
		return nil, fmt.Errorf("format de log inconnu %q (text|json)", format)
	}
}

// setupLogger installe le logger par défaut sur stderr selon --log-format.
func setupLogger(format string) error {
	h, err := newLogHandler(format, os.Stderr)
	if err != nil {
		return err
	}
	slog.SetDefault(slog.New(h))
	return nil
}
```

Register the flag in BOTH `parseFileFlags` and `parseScanFlags` (alongside the other string flags in each):

```go
	fs.StringVar(&opt.logFormat, "log-format", "text", "format des logs : text | json")
```

In `dispatch`, call `setupLogger` after parsing, before running. In the scan branch, right after `parseScanFlags` succeeds and before `loadEnvAndStat`:

```go
		if err := setupLogger(opt.logFormat); err != nil {
			return 1, err
		}
```

In the single-file branch, right after `parseFileFlags` succeeds and the `showVersion` early-return, before `loadEnvAndStat`:

```go
	if err := setupLogger(opt.logFormat); err != nil {
		return 1, err
	}
```

- [ ] **Step 4: Run the suite**

Run: `go test ./... && go vet ./... && go build ./...`
Expected: all PASS, vet clean.

- [ ] **Step 5: Commit**

```bash
git add cmd/pdf2md/main.go cmd/pdf2md/main_test.go
git commit -m "cmd/pdf2md : --log-format text|json (handler slog)"
```

---

## Task 4: Sidecar `.ocr.json` and `.ocr.err.txt`

**Files:**
- Create: `internal/sidecar/sidecar.go`
- Test: `internal/sidecar/sidecar_test.go`
- Modify: `internal/discovery/walk.go`
- Modify: `cmd/pdf2md/main.go`
- Test: `cmd/pdf2md/main_test.go`

**Interfaces:**
- Consumes: `ocr.Result{Markdown, PageCount, Pages}` and `ocr.Page` (Task 1); `atomic.WriteFile`; `discovery.MarkdownPath`.
- Produces:
  - `sidecar.JSON(res ocr.Result, model, sourcePath string) ([]byte, error)` — normalized bytes with a source SHA-256.
  - `discovery.SidecarPath(pdfPath string) string` → `<base>.ocr.json`; `discovery.ErrorPath(pdfPath string) string` → `<base>.ocr.err.txt`.
  - `options` gains `writeSidecar bool`; `--write-sidecar-json` flag in both modes; `runFile` and `writeResults` write the sidecar (when enabled) and manage `.ocr.err.txt`.

- [ ] **Step 1: Write the failing sidecar unit test**

Create `internal/sidecar/sidecar_test.go`:

```go
package sidecar

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"pachadata.com/pdf2md/v2/internal/ocr"
)

func TestJSON(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "x.pdf")
	content := []byte("%PDF contenu connu")
	os.WriteFile(src, content, 0o644)
	wantSum := sha256.Sum256(content)
	wantHex := hex.EncodeToString(wantSum[:])

	res := ocr.Result{
		Markdown:  "p1\n\np2",
		PageCount: 2,
		Pages:     []ocr.Page{{Index: 0, Markdown: "p1"}, {Index: 1, Markdown: "p2"}},
	}
	data, err := JSON(res, "mistral-ocr-latest", src)
	if err != nil {
		t.Fatalf("JSON: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got["model"] != "mistral-ocr-latest" {
		t.Errorf("model = %v", got["model"])
	}
	if got["source_sha256"] != wantHex {
		t.Errorf("source_sha256 = %v, attendu %s", got["source_sha256"], wantHex)
	}
	if got["page_count"].(float64) != 2 {
		t.Errorf("page_count = %v", got["page_count"])
	}
	pages := got["pages"].([]any)
	if len(pages) != 2 {
		t.Fatalf("pages = %v", pages)
	}
}
```

- [ ] **Step 2: Run the test to verify it fails**

Run: `go test ./internal/sidecar/`
Expected: FAIL (the package/`JSON` does not exist yet).

- [ ] **Step 3: Implement the sidecar package**

Create `internal/sidecar/sidecar.go`:

```go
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
	d := doc{Pages: res.Pages, PageCount: res.PageCount, Model: model, SourceSHA256: sum}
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
```

- [ ] **Step 4: Run the sidecar test**

Run: `go test ./internal/sidecar/`
Expected: PASS.

- [ ] **Step 5: Add the discovery path helpers**

In `internal/discovery/walk.go`, next to `MarkdownPath`, add:

```go
// SidecarPath renvoie le chemin du sidecar .ocr.json voisin d'un PDF.
func SidecarPath(pdfPath string) string {
	return strings.TrimSuffix(pdfPath, filepath.Ext(pdfPath)) + ".ocr.json"
}

// ErrorPath renvoie le chemin du fichier de diagnostic .ocr.err.txt voisin d'un PDF.
func ErrorPath(pdfPath string) string {
	return strings.TrimSuffix(pdfPath, filepath.Ext(pdfPath)) + ".ocr.err.txt"
}
```

(`strings` and `filepath` are already imported in `walk.go`.)

- [ ] **Step 6: Write the failing integration test**

Add to `cmd/pdf2md/main_test.go`:

```go
// mixedBatch renvoie un résultat ou une erreur par custom_id.
type mixedBatch struct {
	results map[string]ocr.BatchResult
}

func (mixedBatch) Convert(context.Context, string, ocr.Options) (ocr.Result, error) {
	return ocr.Result{}, nil
}
func (mixedBatch) SubmitBatch(_ context.Context, jobs []ocr.Job, _ ocr.Options) (ocr.BatchHandle, error) {
	mapping := map[string]string{}
	for _, j := range jobs {
		mapping[j.CustomID] = j.Path
	}
	return ocr.BatchHandle{JobID: "j", OutputFileID: "o", Mapping: mapping}, nil
}
func (mixedBatch) PollBatch(context.Context, ocr.BatchHandle) (ocr.BatchStatus, error) {
	return ocr.BatchStatus{State: ocr.BatchSuccess, OutputFileID: "o"}, nil
}
func (f mixedBatch) FetchResults(_ context.Context, h ocr.BatchHandle) ([]ocr.BatchResult, error) {
	var out []ocr.BatchResult
	for id := range h.Mapping {
		out = append(out, f.results[id])
	}
	return out, nil
}

func TestRunScanSidecarAndErrorFile(t *testing.T) {
	root := t.TempDir()
	good := filepath.Join(root, "good.pdf")
	bad := filepath.Join(root, "bad.pdf")
	os.WriteFile(good, []byte("%PDF good"), 0o644)
	os.WriteFile(bad, []byte("%PDF bad"), 0o644)
	// Diagnostic périmé à supprimer au succès de good.
	os.WriteFile(filepath.Join(root, "good.ocr.err.txt"), []byte("ancien"), 0o644)

	goodID := batch.CustomID(root, good)
	badID := batch.CustomID(root, bad)
	fb := mixedBatch{results: map[string]ocr.BatchResult{
		goodID: {CustomID: goodID, Result: ocr.Result{Markdown: "OK", PageCount: 1, Pages: []ocr.Page{{Index: 0, Markdown: "OK"}}}},
		badID:  {CustomID: badID, Err: "boom"},
	}}

	sum, err := runScan(context.Background(), fb, root, options{writeSidecar: true, model: "mistral-ocr-latest"}, scanOptions{}, immediatePoll)
	if err != nil {
		t.Fatalf("runScan: %v", err)
	}
	if sum.succeeded != 1 || sum.failed != 1 {
		t.Fatalf("résumé = %+v", sum)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "good.md")); string(b) != "OK\n" {
		t.Fatalf("good.md = %q", b)
	}
	if _, err := os.Stat(filepath.Join(root, "good.ocr.json")); err != nil {
		t.Errorf("sidecar good.ocr.json manquant : %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "good.ocr.err.txt")); !os.IsNotExist(err) {
		t.Errorf("good.ocr.err.txt aurait dû être supprimé")
	}
	if b, _ := os.ReadFile(filepath.Join(root, "bad.ocr.err.txt")); len(b) == 0 {
		t.Errorf("bad.ocr.err.txt manquant ou vide")
	}
}
```

- [ ] **Step 7: Run the integration test to verify it fails**

Run: `go test ./cmd/pdf2md/ -run TestRunScanSidecarAndErrorFile`
Expected: FAIL (build error: `options` has no field `writeSidecar`; no sidecar/error-file writing yet).

- [ ] **Step 8: Wire the flag, sidecar, and error file into `cmd/pdf2md`**

In `cmd/pdf2md/main.go`, add to the `options` struct (after `raw`):

```go
	writeSidecar bool // écrire un sidecar .ocr.json à côté de chaque PDF réussi
```

Register the flag in BOTH `parseFileFlags` and `parseScanFlags` (alongside the bool flags):

```go
	fs.BoolVar(&opt.writeSidecar, "write-sidecar-json", false, "écrire un sidecar .ocr.json à côté de chaque PDF réussi")
```

Add imports `"errors"` (already present), `"io/fs"`, and the internal package `"pachadata.com/pdf2md/v2/internal/sidecar"`.

Add these helpers:

```go
// writeSidecarFile écrit le sidecar .ocr.json à côté du PDF source.
func writeSidecarFile(pdfPath string, res ocr.Result, model string) error {
	data, err := sidecar.JSON(res, model, pdfPath)
	if err != nil {
		return err
	}
	return atomic.WriteFile(discovery.SidecarPath(pdfPath), data, 0o644)
}

// writeErrorFile écrit un diagnostic d'échec à côté du PDF (best-effort).
func writeErrorFile(pdfPath, msg string) {
	content := fmt.Sprintf("source: %s\nerreur: %s\n", pdfPath, msg)
	if err := atomic.WriteFile(discovery.ErrorPath(pdfPath), []byte(content), 0o644); err != nil {
		slog.Warn("écriture .ocr.err.txt impossible", "path", discovery.ErrorPath(pdfPath), "err", err)
	}
}

// removeStaleError supprime un .ocr.err.txt périmé après un succès (best-effort).
func removeStaleError(pdfPath string) {
	if err := os.Remove(discovery.ErrorPath(pdfPath)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		slog.Warn("suppression .ocr.err.txt impossible", "path", discovery.ErrorPath(pdfPath), "err", err)
	}
}
```

In `runFile`, after the output switch writes the markdown, add the sidecar (before `return nil`). Replace the body of `runFile` from the `switch` onward with:

```go
	switch opt.out {
	case "-":
		if _, err := os.Stdout.WriteString(md); err != nil {
			return err
		}
	case "":
		if err := atomic.WriteFile(discovery.MarkdownPath(input), []byte(md), 0o644); err != nil {
			return err
		}
	default:
		if err := atomic.WriteFile(opt.out, []byte(md), 0o644); err != nil {
			return err
		}
	}
	if opt.writeSidecar {
		if err := writeSidecarFile(input, res, opt.model); err != nil {
			return fmt.Errorf("sidecar de %s : %w", input, err)
		}
	}
	return nil
```

In `writeResults`, handle the error file on failure and the sidecar/stale-cleanup on success. Replace the loop body:

```go
	for _, r := range results {
		path, ok := h.Mapping[r.CustomID]
		if !ok {
			failed++
			continue
		}
		if r.Err != "" {
			writeErrorFile(path, r.Err)
			failed++
			continue
		}
		md := clean.Render([]string{r.Result.Markdown}, opt.raw)
		if err := atomic.WriteFile(discovery.MarkdownPath(path), []byte(md), 0o644); err != nil {
			return succeeded, failed, err
		}
		if opt.writeSidecar {
			if err := writeSidecarFile(path, r.Result, opt.model); err != nil {
				return succeeded, failed, err
			}
		}
		removeStaleError(path)
		succeeded++
	}
```

- [ ] **Step 9: Run the integration test, then the whole suite**

Run: `go test ./cmd/pdf2md/ -run TestRunScanSidecarAndErrorFile` then `go test ./... && go vet ./... && go build ./...`
Expected: all PASS, vet clean, build clean.

- [ ] **Step 10: Commit**

```bash
git add internal/sidecar/ internal/discovery/walk.go cmd/pdf2md/main.go cmd/pdf2md/main_test.go
git commit -m "sidecar .ocr.json (--write-sidecar-json) et .ocr.err.txt sur échec en scan"
```

---

## Final verification

- [ ] Run the whole suite: `go test ./... && go vet ./... && go build ./...`. Expected: all PASS.
- [ ] Confirm no third-party dependency crept in: `go list -m all` shows only the module and the toolchain.
- [ ] Build and smoke the flags: `go build -o /tmp/pdf2md ./cmd/pdf2md && /tmp/pdf2md scan -h 2>&1 | grep -E "log-format|write-sidecar-json"` shows both new flags; `/tmp/pdf2md -h 2>&1 | grep -E "pages|log-format|write-sidecar-json"` shows them on the single-file usage too (note `--pages` is single-file only); then `rm -f /tmp/pdf2md`.
