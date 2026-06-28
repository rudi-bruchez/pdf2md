# pdf2md P1 backend local Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add an offline `local` OCR backend that shells out to `lit` (liteparse/Tesseract), with the conservative-vs-aggressive cleaning reprised from pinakes, and wire the P0 auto-selection (mistral if an API key is present, else local with a warning).

**Architecture:** A new `internal/ocr/local.go` backend (an `ocr.Backend`, not a `BatchBackend`) reprises pinakes' `OCR`/`OCRAvailable`; its raw `lit` text is cleaned by `cleanPDFText` reprised into `internal/ocr/local_clean.go`. `cmd/pdf2md` selects the backend through a pure `selectBackend` helper and warns on fallback. `lit` is invoked through a substitutable `execCommand` var so tests need no real binary.

**Tech Stack:** Go 1.26 stdlib only (`os/exec`, `bytes`, `strings`, `strconv`, `unicode`, `log/slog`).

## Global Constraints

- Go 1.26.2 toolchain; module `pachadata.com/pdf2md/v2`.
- Stdlib only. No new third-party dependencies.
- Go idiomatic: errors wrapped with `fmt.Errorf("…: %w", err)`; `context.Context` first parameter; only `main` calls `os.Exit`.
- Comments and user-facing strings in French, matching existing packages.
- The `local` backend is single-file only (not a `BatchBackend`); `scan --backend local` keeps the existing "ne supporte pas le mode batch" error.
- Backend auto-selection: empty `--backend` → `mistral` if `MISTRAL_API_KEY` is set, else `local` with a stderr warning; explicit `--backend mistral`/`local` forces that backend.
- The `local` backend reprises `~/Sources/Repos/atelier/pinakes/internal/convert/` faithfully: `clean.go` (`cleanPDFText` and helpers) and `ocr.go`/`convert.go` (the `lit parse … --format text --ocr-language … -q` invocation and the `execCommand`/`runCapture` exec pattern).
- `lit` is invoked as: `lit parse <path> --format text --ocr-language <lang> -q`; default lang `fra`.

---

## File Structure

- `internal/ocr/local_clean.go` (new) — `cleanPDFText` and helpers, reprised from pinakes `clean.go`. Aggressive cleaning for raw OCR text (form-feed pages, header/footer stripping, dehyphenation, paragraph rejoin).
- `internal/ocr/local_clean_test.go` (new) — unit tests reprised from pinakes `clean_test.go`.
- `internal/ocr/local.go` (new) — `newLocal` (registers `local`, checks `lit`), `local.Convert`, `runLit` (via substitutable `execCommand`), `nbPages`.
- `internal/ocr/local_test.go` (new) — `Convert` tests via a fake `lit` helper process; `newLocal` availability tests via a substitutable `lookPath`.
- `internal/ocr/ocr.go` — add `Lang string` to `Options`.
- `cmd/pdf2md/main.go` — `selectBackend`; `buildBackend` calls it and warns on fallback; `ocrOptions` maps `opt.lang`; `--backend` help text updated.
- `cmd/pdf2md/main_test.go` — `selectBackend` table test.

---

## Task 1: Reprise `cleanPDFText` (raw-OCR cleaning)

**Files:**
- Create: `internal/ocr/local_clean.go`
- Test: `internal/ocr/local_clean_test.go`

**Interfaces:**
- Consumes: nothing.
- Produces: `func cleanPDFText(raw []byte) []byte` — splits on form-feed, drops recurring header/footer lines and isolated page numbers, dehyphenates, and rejoins paragraphs (one line per paragraph, blank line between). Plus unexported helpers `headerLines`, `isPageNumber`, `rejoinParagraphs`, `endsHyphenatedWord`, `startsLower`.

Note: until Task 2 calls `cleanPDFText` from production code, an `unusedfunc` linter may report it as unused-in-production; it is exercised by this task's tests and wired in Task 2. `go vet`/`go build` stay green.

- [ ] **Step 1: Write the failing tests (reprised from pinakes)**

Create `internal/ocr/local_clean_test.go`:

```go
package ocr

import (
	"strings"
	"testing"
)

func TestCleanPDFTextRejoint(t *testing.T) {
	in := "Ligne un\nqui continue\n\nAutre paragraphe\n"
	got := string(cleanPDFText([]byte(in)))
	want := "Ligne un qui continue\n\nAutre paragraphe\n"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestCleanPDFTextDecesure(t *testing.T) {
	in := "homéo-\nstasie du corps\n"
	got := string(cleanPDFText([]byte(in)))
	want := "homéostasie du corps\n"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestCleanPDFTextStripHeadersAndPageNumbers(t *testing.T) {
	page1 := "EN-TÊTE COURANT\n\nUn premier paragraphe.\n\n42\n"
	page2 := "EN-TÊTE COURANT\n\nUn second paragraphe.\n\n43\n"
	got := string(cleanPDFText([]byte(page1 + "\f" + page2)))
	if strings.Contains(got, "EN-TÊTE") {
		t.Fatalf("en-tête récurrent non retiré : %q", got)
	}
	if strings.Contains(got, "42") || strings.Contains(got, "43") {
		t.Fatalf("numéro de page non retiré : %q", got)
	}
	if !strings.Contains(got, "Un premier paragraphe.") || !strings.Contains(got, "Un second paragraphe.") {
		t.Fatalf("contenu perdu : %q", got)
	}
}
```

- [ ] **Step 2: Run the tests to verify they fail**

Run: `go test ./internal/ocr/ -run TestCleanPDFText`
Expected: FAIL (build error: `undefined: cleanPDFText`).

- [ ] **Step 3: Write `cleanPDFText` and helpers (reprised from pinakes)**

Create `internal/ocr/local_clean.go`:

```go
package ocr

import (
	"strconv"
	"strings"
	"unicode"
)

// maxHeaderLineLen : longueur max d'une ligne candidate en-tête/pied.
const maxHeaderLineLen = 80

// cleanPDFText nettoie le texte brut de lit/pdftotext : retire en-têtes/pieds et
// numéros de page (par page, séparées par le form-feed \f), recolle les césures,
// puis rejoint les lignes d'un même paragraphe (une ligne par paragraphe).
// Préserve le wording mot pour mot. Repris de pinakes/internal/convert/clean.go.
func cleanPDFText(raw []byte) []byte {
	pages := strings.Split(string(raw), "\f")
	drop := headerLines(pages)

	var lines []string
	for _, p := range pages {
		for _, ln := range strings.Split(p, "\n") {
			t := strings.TrimSpace(ln)
			if t != "" && (drop[t] || isPageNumber(t)) {
				continue
			}
			lines = append(lines, ln)
		}
	}
	return []byte(rejoinParagraphs(lines))
}

// headerLines repère les lignes courtes récurrentes (en-têtes/pieds) présentes
// sur au moins la moitié des pages (et au moins 2 pages).
func headerLines(pages []string) map[string]bool {
	if len(pages) < 2 {
		return nil
	}
	count := map[string]int{}
	for _, p := range pages {
		seen := map[string]bool{}
		for _, ln := range strings.Split(p, "\n") {
			t := strings.TrimSpace(ln)
			if t == "" || len(t) > maxHeaderLineLen || seen[t] {
				continue
			}
			seen[t] = true
			count[t]++
		}
	}
	threshold := (len(pages) + 1) / 2
	if threshold < 2 {
		threshold = 2
	}
	drop := map[string]bool{}
	for t, n := range count {
		if n >= threshold {
			drop[t] = true
		}
	}
	return drop
}

// isPageNumber renvoie vrai si la ligne (déjà trim) n'est qu'un entier.
func isPageNumber(t string) bool {
	if t == "" {
		return false
	}
	_, err := strconv.Atoi(t)
	return err == nil
}

// rejoinParagraphs recolle les césures en fin de ligne et fusionne les lignes
// consécutives non vides en un seul paragraphe ; une ligne vide sépare deux
// paragraphes.
func rejoinParagraphs(lines []string) string {
	var paras []string
	var para strings.Builder
	flush := func() {
		if para.Len() > 0 {
			paras = append(paras, para.String())
			para.Reset()
		}
	}
	for _, ln := range lines {
		t := strings.TrimSpace(ln)
		if t == "" {
			flush()
			continue
		}
		if para.Len() == 0 {
			para.WriteString(t)
			continue
		}
		cur := para.String()
		if endsHyphenatedWord(cur) && startsLower(t) {
			para.Reset()
			para.WriteString(strings.TrimSuffix(cur, "-"))
			para.WriteString(t)
		} else {
			para.WriteByte(' ')
			para.WriteString(t)
		}
	}
	flush()
	if len(paras) == 0 {
		return ""
	}
	return strings.Join(paras, "\n\n") + "\n"
}

// endsHyphenatedWord : s finit par « lettre- » (césure probable).
func endsHyphenatedWord(s string) bool {
	rs := []rune(s)
	return len(rs) >= 2 && rs[len(rs)-1] == '-' && unicode.IsLetter(rs[len(rs)-2])
}

// startsLower : la première rune de s est une minuscule.
func startsLower(s string) bool {
	for _, r := range s {
		return unicode.IsLower(r)
	}
	return false
}
```

- [ ] **Step 4: Run the tests to verify they pass**

Run: `go test ./internal/ocr/ && go vet ./internal/ocr/ && go build ./...`
Expected: PASS, vet clean, build clean.

- [ ] **Step 5: Commit**

```bash
git add internal/ocr/local_clean.go internal/ocr/local_clean_test.go
git commit -m "internal/ocr : reprise cleanPDFText (nettoyage du texte OCR brut, ex pinakes)"
```

---

## Task 2: The `local` backend

**Files:**
- Create: `internal/ocr/local.go`
- Test: `internal/ocr/local_test.go`
- Modify: `internal/ocr/ocr.go`

**Interfaces:**
- Consumes: `cleanPDFText` (Task 1); `Result`, `Options`, `Config`, `Backend`, `Register` (existing).
- Produces:
  - `Options` gains `Lang string`.
  - `newLocal(cfg Config) (Backend, error)` registered as `local`; errors if `lit` is absent.
  - `*local` implements `Convert`. Package vars `execCommand` (default `exec.CommandContext`) and `lookPath` (default `exec.LookPath`) are substitutable in tests.

- [ ] **Step 1: Add `Lang` to `Options`**

In `internal/ocr/ocr.go`, add a field to `Options` (after `Pages`):

```go
	Lang          string // langue OCR du backend local (format Tesseract, ex. fra)
```

- [ ] **Step 2: Write the failing test**

Create `internal/ocr/local_test.go`:

```go
package ocr

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// fakeLit renvoie un *exec.Cmd qui ré-exécute le binaire de test en mode helper,
// pour simuler `lit` sans l'installer.
func fakeLit(ctx context.Context, name string, args ...string) *exec.Cmd {
	cs := append([]string{"-test.run=TestHelperLit", "--", name}, args...)
	cmd := exec.CommandContext(ctx, os.Args[0], cs...)
	cmd.Env = append(os.Environ(), "GO_WANT_HELPER=1")
	return cmd
}

func fakeLitFail(ctx context.Context, name string, args ...string) *exec.Cmd {
	cs := append([]string{"-test.run=TestHelperLit", "--", name}, args...)
	cmd := exec.CommandContext(ctx, os.Args[0], cs...)
	cmd.Env = append(os.Environ(), "GO_WANT_HELPER=1", "GO_HELPER_FAIL=1")
	return cmd
}

// TestHelperLit n'est pas un vrai test : exécuté comme sous-processus par fakeLit,
// il émule la sortie texte de `lit` (2 pages, en-tête récurrent, numéros de page).
func TestHelperLit(t *testing.T) {
	if os.Getenv("GO_WANT_HELPER") != "1" {
		return
	}
	if os.Getenv("GO_HELPER_FAIL") == "1" {
		fmt.Fprintln(os.Stderr, "lit: échec simulé")
		os.Exit(1)
	}
	fmt.Fprint(os.Stdout, "EN-TÊTE\n\nPremier paragraphe\nqui continue.\n\n1\n\fEN-TÊTE\n\nSecond paragraphe.\n\n2\n")
	os.Exit(0)
}

func TestLocalConvert(t *testing.T) {
	orig := execCommand
	execCommand = fakeLit
	defer func() { execCommand = orig }()

	l := &local{}
	res, err := l.Convert(context.Background(), "x.pdf", Options{Lang: "fra"})
	if err != nil {
		t.Fatalf("Convert: %v", err)
	}
	if strings.Contains(res.Markdown, "EN-TÊTE") {
		t.Errorf("en-tête non retiré : %q", res.Markdown)
	}
	if !strings.Contains(res.Markdown, "Premier paragraphe qui continue.") {
		t.Errorf("paragraphe non rejoint : %q", res.Markdown)
	}
	if res.PageCount != 2 {
		t.Errorf("PageCount = %d, attendu 2", res.PageCount)
	}
}

func TestLocalConvertRaw(t *testing.T) {
	orig := execCommand
	execCommand = fakeLit
	defer func() { execCommand = orig }()

	l := &local{}
	res, err := l.Convert(context.Background(), "x.pdf", Options{Raw: true})
	if err != nil {
		t.Fatalf("Convert: %v", err)
	}
	if !strings.Contains(res.Markdown, "EN-TÊTE") {
		t.Errorf("--raw devrait préserver le texte brut : %q", res.Markdown)
	}
}

func TestLocalConvertExecError(t *testing.T) {
	orig := execCommand
	execCommand = fakeLitFail
	defer func() { execCommand = orig }()

	l := &local{}
	if _, err := l.Convert(context.Background(), "x.pdf", Options{}); err == nil {
		t.Error("un échec de lit devrait remonter une erreur")
	}
}

func TestNewLocalMissingLit(t *testing.T) {
	orig := lookPath
	lookPath = func(string) (string, error) { return "", errors.New("introuvable") }
	defer func() { lookPath = orig }()
	if _, err := newLocal(Config{}); err == nil {
		t.Error("lit absent devrait renvoyer une erreur")
	}
}

func TestNewLocalRegistered(t *testing.T) {
	orig := lookPath
	lookPath = func(string) (string, error) { return "/usr/bin/lit", nil }
	defer func() { lookPath = orig }()
	b, err := New("local", Config{})
	if err != nil {
		t.Fatalf("New(local): %v", err)
	}
	if _, ok := b.(*local); !ok {
		t.Errorf("type %T, attendu *local", b)
	}
}
```

- [ ] **Step 3: Run the test to verify it fails**

Run: `go test ./internal/ocr/ -run "Local"`
Expected: FAIL (build error: `undefined: execCommand`, `lookPath`, `local`, `newLocal`).

- [ ] **Step 4: Write the `local` backend**

Create `internal/ocr/local.go`:

```go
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
func nbPages(raw []byte) int {
	return strings.Count(string(raw), "\f") + 1
}
```

- [ ] **Step 5: Run the suite to verify it passes**

Run: `go test ./internal/ocr/ && go vet ./internal/ocr/ && go build ./...`
Expected: PASS (all ocr tests, including the helper-process Convert tests and the registry tests), vet clean, build clean.

- [ ] **Step 6: Commit**

```bash
git add internal/ocr/local.go internal/ocr/local_test.go internal/ocr/ocr.go
git commit -m "internal/ocr : backend local (lit/liteparse), Options.Lang"
```

---

## Task 3: Backend auto-selection in the CLI

**Files:**
- Modify: `cmd/pdf2md/main.go`
- Test: `cmd/pdf2md/main_test.go`

**Interfaces:**
- Consumes: `ocr.New`, `ocr.Config`, the `local` backend registered as `local` (Task 2), `ocr.Options.Lang` (Task 2).
- Produces:
  - `func selectBackend(explicit string, hasKey bool) (name string, warn bool)`.
  - `buildBackend` uses it and warns on fallback; `ocrOptions` maps `opt.lang` to `Options.Lang`; the `--backend` help text mentions `local`.

- [ ] **Step 1: Write the failing test**

Add to `cmd/pdf2md/main_test.go`:

```go
func TestSelectBackend(t *testing.T) {
	cases := []struct {
		explicit string
		hasKey   bool
		name     string
		warn     bool
	}{
		{"", true, "mistral", false},
		{"", false, "local", true},
		{"mistral", true, "mistral", false},
		{"mistral", false, "mistral", false},
		{"local", true, "local", false},
		{"local", false, "local", false},
	}
	for _, c := range cases {
		name, warn := selectBackend(c.explicit, c.hasKey)
		if name != c.name || warn != c.warn {
			t.Errorf("selectBackend(%q, %v) = (%q, %v), attendu (%q, %v)",
				c.explicit, c.hasKey, name, warn, c.name, c.warn)
		}
	}
}
```

- [ ] **Step 2: Run the test to verify it fails**

Run: `go test ./cmd/pdf2md/ -run TestSelectBackend`
Expected: FAIL (build error: `undefined: selectBackend`).

- [ ] **Step 3: Implement `selectBackend` and rewire `buildBackend`**

In `cmd/pdf2md/main.go`, add `selectBackend` and replace `buildBackend`:

```go
// selectBackend choisit le backend selon le flag explicite et la présence d'une
// clé Mistral. warn signale un repli (à journaliser sur stderr).
func selectBackend(explicit string, hasKey bool) (name string, warn bool) {
	if explicit != "" {
		return explicit, false
	}
	if hasKey {
		return "mistral", false
	}
	return "local", true
}

// buildBackend construit le backend OCR : explicite via --backend, sinon auto
// (mistral si clé, sinon repli local avec avertissement).
func buildBackend(opt options) (ocr.Backend, error) {
	hasKey := os.Getenv("MISTRAL_API_KEY") != ""
	name, warn := selectBackend(opt.backend, hasKey)
	if warn {
		slog.Warn("MISTRAL_API_KEY absente, repli sur l'OCR local lit")
	}
	baseURL := opt.baseURL
	if baseURL == "" {
		baseURL = os.Getenv("MISTRAL_BASE_URL")
	}
	b, err := ocr.New(name, ocr.Config{
		APIKey:    os.Getenv("MISTRAL_API_KEY"),
		BaseURL:   baseURL,
		UserAgent: "pdf2md/" + version,
	})
	if err != nil && warn {
		return nil, fmt.Errorf("aucun backend disponible (ni clé Mistral ni binaire lit) : %w", err)
	}
	return b, err
}
```

- [ ] **Step 4: Map `Lang` and update the help text**

In `ocrOptions` (`cmd/pdf2md/main.go`), add the `Lang` field to the returned `ocr.Options`:

```go
	return ocr.Options{
		Model:       opt.model,
		TableFormat: tf,
		Pages:       opt.pages,
		Lang:        opt.lang,
		Raw:         opt.raw,
	}
```

Update the `--backend` help text in BOTH `parseFileFlags` and `parseScanFlags` (both currently read `"mistral (défaut)"`):

```go
	fs.StringVar(&opt.backend, "backend", "", "mistral | local (défaut : auto)")
```

- [ ] **Step 5: Run the suite**

Run: `go test ./... && go vet ./... && go build ./...`
Expected: all PASS, vet clean, build clean.

- [ ] **Step 6: Commit**

```bash
git add cmd/pdf2md/main.go cmd/pdf2md/main_test.go
git commit -m "cmd/pdf2md : auto-sélection du backend (selectBackend), --backend local, --lang"
```

---

## Final verification

- [ ] Run the whole suite: `go test ./... && go vet ./... && go build ./...`. Expected: all PASS.
- [ ] Confirm no third-party dependency crept in: `go list -m all` shows only the module and the toolchain.
- [ ] Real `lit` smoke (this machine has `lit` 2.0.8): `go build -o /tmp/pdf2md ./cmd/pdf2md` then, on a small text-layer PDF you have, `/tmp/pdf2md --backend local <some.pdf> && head -5 "<some>.md"` should produce cleaned markdown with no API key; also `env -u MISTRAL_API_KEY /tmp/pdf2md <some.pdf> 2>&1 | head -1` should emit the fallback warning. Then `rm -f /tmp/pdf2md`. (If no suitable PDF is at hand, skip this manual step; the unit tests cover the logic.)
