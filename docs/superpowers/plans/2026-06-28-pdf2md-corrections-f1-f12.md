# Corrections costaud F1-F12 — plan d'implémentation

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Corriger les douze findings de la revue xhigh (perte de données, robustesse, nettoyage) dans pdf2md.

**Architecture:** Corrections ciblées par fichier, chacune en TDD. Décisions verrouillées : sortie batch parsée en streaming (F1), pages CLI 1-based converties en 0-based (F7), glob invalide en échec immédiat (F3). Aucune refonte au-delà des corrections.

**Tech Stack:** Go 1.26, stdlib uniquement (`bufio`, `io`, `crypto/sha256`, `encoding/json`, `strconv`, `syscall`). Module `pachadata.com/pdf2md/v2`.

## Global Constraints

- Stdlib uniquement, aucune dépendance tierce.
- Commentaires et chaînes utilisateur en français.
- La clé API (`MISTRAL_API_KEY`) et les payloads base64 ne sont jamais journalisés ; F2 ne capture que le corps d'erreur renvoyé par l'API.
- Secrets via `.env` / `os.Getenv`, jamais en dur.
- `gofmt` propre, `go vet ./...` sans erreur, `go test -race ./...` vert.

---

## File Structure

- `internal/ocr/ocr.go` (modifié) : champ `Result.SourceSHA256` (F9) ; consts `DefaultModel`, `DefaultTableFormat` (F11).
- `internal/ocr/mistral.go` (modifié) : consts (F11) ; `Convert` lecture unique + sha256 (F9) ; `doStream` + `FetchResults` + `parseBatchOutput` streaming (F1) ; capture d'erreur batch (F2).
- `internal/sidecar/sidecar.go` (modifié) : encodeur sans échappement HTML (F5) ; usage de `Result.SourceSHA256` (F9).
- `internal/discovery/walk.go` (modifié) : validation des globs (F3) ; `stripExt` (F12).
- `internal/ocr/local.go` (modifié) : `nbPages` => 0 si vide (F8).
- `cmd/pdf2md/main.go` (modifié) : `syscall.SIGTERM` (F4) ; `registerCommonFlags` (F10) ; consts (F11) ; `pagesToZeroBased` + câblage (F7) ; garde résultat vide dans `runFile` (F6).
- `cmd/pdf2md/scan.go` (modifié) : garde résultat vide dans `writeResults` (F6).

Ordre des tâches : F11 d'abord (constantes référencées ailleurs), puis les corrections par fichier.

---

## Task 1 : Constantes partagées de défauts (F11)

**Files:**
- Modify: `internal/ocr/ocr.go`
- Modify: `internal/ocr/mistral.go`
- Modify: `cmd/pdf2md/main.go`
- Test: `cmd/pdf2md/main_test.go`

**Interfaces:**
- Produces : `ocr.DefaultModel = "mistral-ocr-latest"`, `ocr.DefaultTableFormat = "markdown"` (utilisés par les tâches suivantes et les flags).

- [ ] **Step 1 : Écrire le test du défaut câblé**

Ajouter dans `cmd/pdf2md/main_test.go` :

```go
func TestDefaultsFromConsts(t *testing.T) {
	opt, _, err := parseFileFlags([]string{"x.pdf"})
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if opt.model != ocr.DefaultModel {
		t.Fatalf("model défaut = %q, attendu %q", opt.model, ocr.DefaultModel)
	}
	if got := ocrOptions(options{}).TableFormat; got != ocr.DefaultTableFormat {
		t.Fatalf("table_format défaut = %q, attendu %q", got, ocr.DefaultTableFormat)
	}
}
```

- [ ] **Step 2 : Lancer le test, vérifier l'échec**

Run: `rtk go test ./cmd/pdf2md/ -run TestDefaultsFromConsts`
Expected: échec de compilation (`ocr.DefaultModel` indéfini).

- [ ] **Step 3 : Ajouter les constantes dans `ocr.go`**

Dans `internal/ocr/ocr.go`, juste après le bloc `import (...)`, ajouter :

```go
// Défauts partagés du backend OCR cloud, référencés par les flags CLI et la
// construction de requête.
const (
	DefaultModel       = "mistral-ocr-latest"
	DefaultTableFormat = "markdown"
)
```

- [ ] **Step 4 : Utiliser les constantes dans `mistral.go`**

Dans `internal/ocr/mistral.go`, fonction `ocrRequestBody`, remplacer :

```go
	model := opt.Model
	if model == "" {
		model = DefaultModel
	}
	tf := opt.TableFormat
	if tf == "" {
		tf = DefaultTableFormat
	}
```

Et dans `SubmitBatch`, remplacer le bloc :

```go
	model := opt.Model
	if model == "" {
		model = DefaultModel
	}
```

- [ ] **Step 5 : Utiliser les constantes dans `main.go`**

Dans `cmd/pdf2md/main.go` : dans `parseFileFlags` et `parseScanFlags`, remplacer le défaut `"mistral-ocr-latest"` du flag `model` par `ocr.DefaultModel` ; dans `parseScanFlags`, remplacer le défaut `"markdown"` du flag `table-format` par `ocr.DefaultTableFormat` ; dans `ocrOptions`, remplacer :

```go
	tf := opt.tableFormat
	if tf == "" {
		tf = ocr.DefaultTableFormat
	}
```

- [ ] **Step 6 : Lancer le test, vérifier qu'il passe**

Run: `rtk go test ./cmd/pdf2md/ -run TestDefaultsFromConsts`
Expected: PASS.

- [ ] **Step 7 : Suite complète**

Run: `rtk go test -race ./...`
Expected: PASS.

- [ ] **Step 8 : Commit**

```bash
rtk git add internal/ocr/ocr.go internal/ocr/mistral.go cmd/pdf2md/main.go cmd/pdf2md/main_test.go
rtk git commit -m "refactor(ocr) : constantes partagées DefaultModel/DefaultTableFormat (F11)"
```

---

## Task 2 : Validation des globs et `stripExt` (F3, F12)

**Files:**
- Modify: `internal/discovery/walk.go`
- Test: `internal/discovery/walk_test.go`

**Interfaces:**
- Produces : `Walk` renvoie une erreur enveloppant `filepath.ErrBadPattern` sur un motif invalide ; helper privé `stripExt(p string) string`.

- [ ] **Step 1 : Écrire les tests**

Ajouter dans `internal/discovery/walk_test.go` :

```go
func TestWalkRejectsBadGlob(t *testing.T) {
	_, err := Walk(t.TempDir(), Options{ExcludeGlobs: []string{"[draft"}})
	if err == nil {
		t.Fatal("un motif invalide doit renvoyer une erreur")
	}
	if !errors.Is(err, filepath.ErrBadPattern) {
		t.Fatalf("err = %v, attendu ErrBadPattern", err)
	}
}

func TestStripExtPaths(t *testing.T) {
	if got := MarkdownPath("/x/y.pdf"); got != "/x/y.md" {
		t.Fatalf("MarkdownPath = %q", got)
	}
	if got := SidecarPath("/x/y.pdf"); got != "/x/y.ocr.json" {
		t.Fatalf("SidecarPath = %q", got)
	}
	if got := ErrorPath("/x/y.pdf"); got != "/x/y.ocr.err.txt" {
		t.Fatalf("ErrorPath = %q", got)
	}
	if got := MarkdownPath("/x/noext"); got != "/x/noext.md" {
		t.Fatalf("MarkdownPath sans extension = %q", got)
	}
}
```

Vérifier que `walk_test.go` importe `errors` et `path/filepath` (les ajouter au bloc d'import si absents).

- [ ] **Step 2 : Lancer les tests, vérifier l'échec**

Run: `rtk go test ./internal/discovery/ -run 'TestWalkRejectsBadGlob|TestStripExtPaths'`
Expected: `TestWalkRejectsBadGlob` échoue (aucune erreur renvoyée) ; `TestStripExtPaths` passe déjà (comportement inchangé).

- [ ] **Step 3 : Valider les globs au début de `Walk`**

Dans `internal/discovery/walk.go`, fonction `Walk`, juste après le calcul de `absRoot` (et avant `filepath.WalkDir`), ajouter :

```go
	for _, g := range opt.ExcludeGlobs {
		if _, err := filepath.Match(g, ""); err != nil {
			return nil, fmt.Errorf("motif --exclude-glob invalide %q : %w", g, err)
		}
	}
```

- [ ] **Step 4 : Ajouter `stripExt` et l'utiliser**

Dans `internal/discovery/walk.go`, ajouter le helper et réécrire les trois fonctions de chemin :

```go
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
```

- [ ] **Step 5 : Lancer les tests, vérifier qu'ils passent**

Run: `rtk go test ./internal/discovery/`
Expected: PASS (tous les tests du paquet).

- [ ] **Step 6 : Commit**

```bash
rtk git add internal/discovery/walk.go internal/discovery/walk_test.go
rtk git commit -m "fix(discovery) : glob invalide en échec clair (F3), helper stripExt (F12)"
```

---

## Task 3 : `nbPages` renvoie 0 pour une sortie vide (F8)

**Files:**
- Modify: `internal/ocr/local.go`
- Test: `internal/ocr/local_test.go` (créé si absent)

- [ ] **Step 1 : Écrire le test**

Créer (ou compléter) `internal/ocr/local_test.go` :

```go
package ocr

import "testing"

func TestNbPages(t *testing.T) {
	if got := nbPages(nil); got != 0 {
		t.Fatalf("nbPages(nil) = %d, attendu 0", got)
	}
	if got := nbPages([]byte("   \n\t")); got != 0 {
		t.Fatalf("nbPages(blanc) = %d, attendu 0", got)
	}
	if got := nbPages([]byte("a")); got != 1 {
		t.Fatalf("nbPages(\"a\") = %d, attendu 1", got)
	}
	if got := nbPages([]byte("a\fb")); got != 2 {
		t.Fatalf("nbPages(\"a\\fb\") = %d, attendu 2", got)
	}
}
```

- [ ] **Step 2 : Lancer le test, vérifier l'échec**

Run: `rtk go test ./internal/ocr/ -run TestNbPages`
Expected: échec (`nbPages(nil)` renvoie 1).

- [ ] **Step 3 : Corriger `nbPages`**

Dans `internal/ocr/local.go`, remplacer `nbPages` par :

```go
// nbPages compte les pages d'une sortie lit (sections séparées par le form-feed).
// Une sortie vide ou blanche compte 0 page.
func nbPages(raw []byte) int {
	if len(bytes.TrimSpace(raw)) == 0 {
		return 0
	}
	return strings.Count(string(raw), "\f") + 1
}
```

(`bytes` et `strings` sont déjà importés dans `local.go`.)

- [ ] **Step 4 : Lancer le test, vérifier qu'il passe**

Run: `rtk go test ./internal/ocr/ -run TestNbPages`
Expected: PASS.

- [ ] **Step 5 : Commit**

```bash
rtk git add internal/ocr/local.go internal/ocr/local_test.go
rtk git commit -m "fix(ocr) : nbPages renvoie 0 pour une sortie vide (F8)"
```

---

## Task 4 : Sidecar sans échappement HTML et réutilisation du sha256 (F5, F9)

**Files:**
- Modify: `internal/ocr/ocr.go` (champ `Result.SourceSHA256`)
- Modify: `internal/ocr/mistral.go` (`Convert` lecture unique + hash)
- Modify: `internal/sidecar/sidecar.go`
- Test: `internal/sidecar/sidecar_test.go`

**Interfaces:**
- Consumes : `ocr.Result` (Task 1 a ajouté les consts ; ici on ajoute un champ).
- Produces : `Result.SourceSHA256 string` ; `mistral.Convert` le remplit ; `sidecar.JSON` l'utilise s'il est non vide.

- [ ] **Step 1 : Écrire les tests sidecar**

Ajouter dans `internal/sidecar/sidecar_test.go` :

```go
func TestSidecarNoHTMLEscape(t *testing.T) {
	res := ocr.Result{
		Pages:        []ocr.Page{{Index: 0, Markdown: "<b> a & b </b>"}},
		PageCount:    1,
		SourceSHA256: "abc123",
	}
	data, err := JSON(res, "m", "/inexistant.pdf")
	if err != nil {
		t.Fatalf("JSON: %v", err)
	}
	if strings.Contains(string(data), `&lt;`) || strings.Contains(string(data), `&`) {
		t.Fatalf("HTML/unicode échappé: %s", data)
	}
	if !strings.Contains(string(data), "<b> a & b </b>") {
		t.Fatalf("markdown altéré: %s", data)
	}
}

func TestSidecarUsesProvidedHash(t *testing.T) {
	res := ocr.Result{PageCount: 1, SourceSHA256: "deadbeef"}
	// Le chemin n'existe pas : si JSON le relisait, il échouerait.
	data, err := JSON(res, "m", "/n/existe/pas.pdf")
	if err != nil {
		t.Fatalf("JSON ne doit pas relire quand SourceSHA256 est fourni: %v", err)
	}
	if !strings.Contains(string(data), "deadbeef") {
		t.Fatalf("hash fourni absent: %s", data)
	}
}

func TestSidecarFallbackReadsFile(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a.pdf")
	if err := os.WriteFile(p, []byte("%PDF"), 0o644); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte("%PDF"))
	want := hex.EncodeToString(sum[:])
	data, err := JSON(ocr.Result{PageCount: 1}, "m", p)
	if err != nil {
		t.Fatalf("JSON: %v", err)
	}
	if !strings.Contains(string(data), want) {
		t.Fatalf("hash calculé absent: %s", data)
	}
}
```

Imports requis du test : `crypto/sha256`, `encoding/hex`, `os`, `path/filepath`, `strings`, `testing`, et `pachadata.com/pdf2md/v2/internal/ocr`. Les ajouter au bloc d'import si absents.

- [ ] **Step 2 : Lancer les tests, vérifier l'échec**

Run: `rtk go test ./internal/sidecar/ -run TestSidecar`
Expected: échec de compilation (`Result.SourceSHA256` indéfini) ou d'assertion.

- [ ] **Step 3 : Ajouter le champ `SourceSHA256` à `Result`**

Dans `internal/ocr/ocr.go`, modifier la struct `Result` :

```go
// Result est la sortie OCR d'un document : markdown fusionné, nombre de pages,
// le markdown par page (pour un éventuel sidecar), et le hash du PDF source.
type Result struct {
	Markdown     string
	PageCount    int
	Pages        []Page
	SourceSHA256 string // hash sha256 du PDF source, rempli par le chemin sync (F9)
}
```

- [ ] **Step 4 : `Convert` lit le PDF une seule fois et calcule le hash**

Dans `internal/ocr/mistral.go`, ajouter `"crypto/sha256"` et `"encoding/hex"` au bloc d'import, ajouter le helper, et modifier `Convert` :

```go
// dataURIAndHash lit le PDF une seule fois et renvoie le data-URI base64 et le
// sha256 hexadécimal des octets source.
func dataURIAndHash(path string) (uri, sum string, err error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", "", fmt.Errorf("lecture du PDF %s : %w", path, err)
	}
	h := sha256.Sum256(data)
	return "data:application/pdf;base64," + base64.StdEncoding.EncodeToString(data), hex.EncodeToString(h[:]), nil
}
```

Et dans `Convert`, remplacer le début :

```go
func (m *mistral) Convert(ctx context.Context, path string, opt Options) (Result, error) {
	uri, sum, err := dataURIAndHash(path)
	if err != nil {
		return Result{}, err
	}
	reqBody := ocrRequestBody(uri, opt)
	raw, err := json.Marshal(reqBody)
	if err != nil {
		return Result{}, fmt.Errorf("encodage requête OCR : %w", err)
	}

	respBytes, err := m.doJSON(ctx, http.MethodPost, "/v1/ocr", raw)
	if err != nil {
		return Result{}, err
	}
	var resp ocrResponse
	if err := json.Unmarshal(respBytes, &resp); err != nil {
		return Result{}, fmt.Errorf("décodage réponse OCR : %w", err)
	}
	res := resultFromOCR(resp)
	res.SourceSHA256 = sum
	return res, nil
}
```

(La fonction `dataURI` existante reste utilisée par `buildJSONL` pour le chemin batch.)

- [ ] **Step 5 : Sidecar : encodeur sans échappement HTML et usage du hash**

Dans `internal/sidecar/sidecar.go`, ajouter `"bytes"` au bloc d'import, et remplacer `JSON` ainsi qu'ajouter le helper d'encodage :

```go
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
```

- [ ] **Step 6 : Lancer les tests sidecar**

Run: `rtk go test ./internal/sidecar/ -run TestSidecar`
Expected: PASS.

- [ ] **Step 7 : Suite complète (un test sidecar existant peut vérifier des octets exacts ; l'ajuster au besoin)**

Run: `rtk go test -race ./...`
Expected: PASS. Si un test sidecar préexistant comparait la sortie exacte de `json.MarshalIndent`, mettre à jour son attendu pour tenir compte du saut de ligne final et de l'absence d'échappement HTML.

- [ ] **Step 8 : Commit**

```bash
rtk git add internal/ocr/ocr.go internal/ocr/mistral.go internal/sidecar/sidecar.go internal/sidecar/sidecar_test.go
rtk git commit -m "fix(sidecar) : pas d'échappement HTML (F5), réutilisation du sha256 en sync (F9)"
```

---

## Task 5 : Sortie batch en streaming et capture d'erreur réelle (F1, F2)

**Files:**
- Modify: `internal/ocr/mistral.go`
- Test: `internal/ocr/mistral_test.go`

**Interfaces:**
- Produces : `parseBatchOutput(r io.Reader) ([]BatchResult, error)` (signature changée depuis `[]byte`) ; méthode `doStream`.

- [ ] **Step 1 : Écrire les tests**

Ajouter dans `internal/ocr/mistral_test.go` :

```go
func TestParseBatchOutputStreamsAllLines(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 1000; i++ {
		fmt.Fprintf(&b, `{"custom_id":"c%d","response":{"status_code":200,"body":{"pages":[{"index":0,"markdown":"p%d"}]}}}`+"\n", i, i)
	}
	res, err := parseBatchOutput(strings.NewReader(b.String()))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(res) != 1000 {
		t.Fatalf("got %d résultats, attendu 1000 (aucune troncature)", len(res))
	}
	if res[999].Result.Markdown != "p999" || res[999].Err != "" {
		t.Fatalf("dernière ligne = %+v", res[999])
	}
}

func TestParseBatchOutputCapturesHTTPError(t *testing.T) {
	line := `{"custom_id":"c1","response":{"status_code":429,"body":{"message":"rate limited"}}}` + "\n"
	res, err := parseBatchOutput(strings.NewReader(line))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(res) != 1 {
		t.Fatalf("got %d résultats, attendu 1", len(res))
	}
	if !strings.Contains(res[0].Err, "429") || !strings.Contains(res[0].Err, "rate limited") {
		t.Fatalf("Err = %q, attendu le code HTTP et le corps réel", res[0].Err)
	}
}

func TestParseBatchOutput2xxDecodes(t *testing.T) {
	line := `{"custom_id":"c1","response":{"status_code":200,"body":{"pages":[{"index":0,"markdown":"hi"}]}}}` + "\n"
	res, err := parseBatchOutput(strings.NewReader(line))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if res[0].Result.Markdown != "hi" || res[0].Err != "" {
		t.Fatalf("résultat 2xx = %+v", res[0])
	}
}
```

Vérifier que `mistral_test.go` importe `fmt` et `strings` (les ajouter si absents).

- [ ] **Step 2 : Mettre à jour les appels existants de `parseBatchOutput`**

Si `mistral_test.go` contient déjà des tests appelant `parseBatchOutput([]byte(...))`, les envelopper en `parseBatchOutput(strings.NewReader(...))` ou `parseBatchOutput(bytes.NewReader(...))`. Ne pas changer leurs assertions.

- [ ] **Step 3 : Lancer les tests, vérifier l'échec**

Run: `rtk go test ./internal/ocr/ -run TestParseBatchOutput`
Expected: échec de compilation (`parseBatchOutput` attend `[]byte`, le test passe un `io.Reader`) puis échecs d'assertion sur la capture d'erreur.

- [ ] **Step 4 : Ajouter `doStream` et brancher `FetchResults`**

Dans `internal/ocr/mistral.go`, ajouter la méthode (le bloc d'import contient déjà `bufio`, `bytes`, `io`, `net/http`) :

```go
// doStream exécute une requête et renvoie la réponse ouverte pour une lecture
// en flux ; l'appelant DOIT fermer resp.Body. Erreur (extrait borné à 1 Mo) si
// le code HTTP n'est pas 2xx. Ne journalise jamais la clé.
func (m *mistral) doStream(ctx context.Context, method, path string, body []byte) (*http.Response, error) {
	var r io.Reader
	if body != nil {
		r = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, m.baseURL+path, r)
	if err != nil {
		return nil, fmt.Errorf("construction requête %s : %w", path, err)
	}
	req.Header.Set("Authorization", "Bearer "+m.apiKey)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", m.ua)

	resp, err := m.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("appel %s : %w", path, err)
	}
	if resp.StatusCode/100 != 2 {
		out, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		return nil, fmt.Errorf("%s : HTTP %d : %s", path, resp.StatusCode, snippet(out))
	}
	return resp, nil
}
```

Remplacer `FetchResults` :

```go
// FetchResults récupère et décode la sortie JSONL d'un job batch terminé, en
// streaming (aucune troncature de la sortie complète).
func (m *mistral) FetchResults(ctx context.Context, h BatchHandle) ([]BatchResult, error) {
	resp, err := m.doStream(ctx, http.MethodGet, "/v1/files/"+h.OutputFileID+"/content", nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return parseBatchOutput(resp.Body)
}
```

- [ ] **Step 5 : Réécrire `parseBatchOutput` (streaming + capture d'erreur)**

Dans `internal/ocr/mistral.go`, remplacer `parseBatchOutput` :

```go
// parseBatchOutput décode chaque ligne JSONL de la sortie d'un job batch, en
// flux. Le buffer par-ligne (64 Mo) borne un document, pas la sortie complète.
func parseBatchOutput(r io.Reader) ([]BatchResult, error) {
	var out []BatchResult
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 1<<20), 64<<20) // lignes JSONL longues (images base64)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var rec struct {
			CustomID string `json:"custom_id"`
			Error    *struct {
				Message string `json:"message"`
			} `json:"error"`
			Response *struct {
				StatusCode int             `json:"status_code"`
				Body       json.RawMessage `json:"body"`
			} `json:"response"`
		}
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			return nil, fmt.Errorf("décodage ligne de sortie batch : %w", err)
		}
		br := BatchResult{CustomID: rec.CustomID}
		switch {
		case rec.Error != nil:
			br.Err = rec.Error.Message
		case rec.Response != nil && rec.Response.StatusCode/100 == 2:
			var body ocrResponse
			if err := json.Unmarshal(rec.Response.Body, &body); err != nil {
				br.Err = fmt.Sprintf("décodage corps batch (custom_id %s) : %v", rec.CustomID, err)
			} else {
				br.Result = resultFromOCR(body)
			}
		case rec.Response != nil:
			br.Err = fmt.Sprintf("HTTP %d : %s", rec.Response.StatusCode, snippet(rec.Response.Body))
		default:
			br.Err = "réponse batch sans corps exploitable"
		}
		out = append(out, br)
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("lecture sortie batch : %w", err)
	}
	return out, nil
}
```

- [ ] **Step 6 : Lancer les tests**

Run: `rtk go test ./internal/ocr/ -run TestParseBatchOutput`
Expected: PASS.

- [ ] **Step 7 : Suite complète**

Run: `rtk go test -race ./...`
Expected: PASS.

- [ ] **Step 8 : Commit**

```bash
rtk git add internal/ocr/mistral.go internal/ocr/mistral_test.go
rtk git commit -m "fix(ocr) : sortie batch en streaming (F1), capture du code+corps d'erreur (F2)"
```

---

## Task 6 : Résultat OCR vide compté comme échec (F6)

**Files:**
- Modify: `cmd/pdf2md/scan.go` (`writeResults`)
- Modify: `cmd/pdf2md/main.go` (`runFile`)
- Test: `cmd/pdf2md/main_test.go`

**Interfaces:**
- Consumes : `writeErrorFile`, `clean.Render`, `mixedBatch`/`fakeBackend` (helpers de test existants).

- [ ] **Step 1 : Écrire les tests**

Ajouter dans `cmd/pdf2md/main_test.go` :

```go
func TestRunScanEmptyResultIsFailure(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, "empty.pdf")
	os.WriteFile(p, []byte("%PDF"), 0o644)
	cid := batch.CustomID(root, p)
	fb := mixedBatch{results: map[string]ocr.BatchResult{
		cid: {CustomID: cid, Result: ocr.Result{Markdown: "   ", PageCount: 1}},
	}}
	sum, err := runScan(context.Background(), fb, root, options{}, scanOptions{}, immediatePoll)
	if err != nil {
		t.Fatalf("runScan: %v", err)
	}
	if sum.succeeded != 0 || sum.failed != 1 {
		t.Fatalf("résumé = %+v, attendu succeeded=0 failed=1", sum)
	}
	if _, e := os.Stat(filepath.Join(root, "empty.md")); !os.IsNotExist(e) {
		t.Fatal("empty.md ne devrait pas être écrit pour un résultat vide")
	}
	if b, _ := os.ReadFile(filepath.Join(root, "empty.ocr.err.txt")); len(b) == 0 {
		t.Fatal("empty.ocr.err.txt manquant")
	}
}

func TestRunFileEmptyResultErrors(t *testing.T) {
	dir := t.TempDir()
	pdf := filepath.Join(dir, "doc.pdf")
	os.WriteFile(pdf, []byte("%PDF"), 0o644)
	err := runFile(context.Background(), fakeBackend{md: "  \n ", pages: 1}, pdf, options{})
	if err == nil {
		t.Fatal("un résultat vide doit renvoyer une erreur")
	}
	if _, e := os.Stat(filepath.Join(dir, "doc.md")); !os.IsNotExist(e) {
		t.Fatal("doc.md ne devrait pas être écrit pour un résultat vide")
	}
}
```

- [ ] **Step 2 : Lancer les tests, vérifier l'échec**

Run: `rtk go test ./cmd/pdf2md/ -run 'TestRunScanEmptyResultIsFailure|TestRunFileEmptyResultErrors'`
Expected: échec (un `.md` vide est écrit et compté `succeeded`).

- [ ] **Step 3 : Garde dans `writeResults` (chemin batch et reprise)**

Dans `cmd/pdf2md/scan.go`, ajouter `"strings"` au bloc d'import, puis dans `writeResults`, après la ligne `md := clean.Render([]string{r.Result.Markdown}, opt.raw)` et avant `atomic.WriteFile`, insérer :

```go
		if strings.TrimSpace(md) == "" {
			writeErrorFile(path, "résultat OCR vide")
			failed++
			continue
		}
```

- [ ] **Step 4 : Garde dans `runFile` (mode fichier unique)**

Dans `cmd/pdf2md/main.go`, fonction `runFile`, après `md := clean.Render([]string{res.Markdown}, opt.raw)` et avant le `switch opt.out`, insérer :

```go
	if strings.TrimSpace(md) == "" {
		return fmt.Errorf("résultat OCR vide pour %s", input)
	}
```

(`strings` est déjà importé dans `main.go`.)

- [ ] **Step 5 : Lancer les tests**

Run: `rtk go test ./cmd/pdf2md/ -run 'TestRunScanEmptyResultIsFailure|TestRunFileEmptyResultErrors'`
Expected: PASS.

- [ ] **Step 6 : Suite complète**

Run: `rtk go test -race ./...`
Expected: PASS.

- [ ] **Step 7 : Commit**

```bash
rtk git add cmd/pdf2md/scan.go cmd/pdf2md/main.go cmd/pdf2md/main_test.go
rtk git commit -m "fix(cmd) : résultat OCR vide compté failed, pas de .md dégénéré (F6)"
```

---

## Task 7 : SIGTERM et factorisation des flags communs (F4, F10)

**Files:**
- Modify: `cmd/pdf2md/main.go`
- Test: `cmd/pdf2md/main_test.go`

**Interfaces:**
- Produces : `registerCommonFlags(fs *flag.FlagSet, opt *options)`.

- [ ] **Step 1 : Écrire le test des flags communs**

Ajouter dans `cmd/pdf2md/main_test.go` :

```go
func TestCommonFlagsParsedInBothModes(t *testing.T) {
	fopt, _, err := parseFileFlags([]string{"--model", "X", "--backend", "local", "f.pdf"})
	if err != nil {
		t.Fatalf("fichier: %v", err)
	}
	if fopt.model != "X" || fopt.backend != "local" {
		t.Fatalf("mode fichier: %+v", fopt)
	}
	sopt, _, _, err := parseScanFlags("scan", []string{"--model", "Y", "--backend", "mistral", "/dir"})
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	if sopt.model != "Y" || sopt.backend != "mistral" {
		t.Fatalf("mode scan: %+v", sopt)
	}
}
```

- [ ] **Step 2 : Lancer le test**

Run: `rtk go test ./cmd/pdf2md/ -run TestCommonFlagsParsedInBothModes`
Expected: PASS (comportement actuel déjà correct ; ce test garde la factorisation iso-comportement).

- [ ] **Step 3 : Ajouter `syscall.SIGTERM` (F4)**

Dans `cmd/pdf2md/main.go`, ajouter `"syscall"` au bloc d'import, et dans `main`, remplacer :

```go
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
```

- [ ] **Step 4 : Ajouter `registerCommonFlags` (F10)**

Dans `cmd/pdf2md/main.go`, ajouter la fonction :

```go
// registerCommonFlags enregistre les flags partagés entre le mode fichier et le
// mode scan. Les flags propres à chaque mode restent dans leur parseur.
func registerCommonFlags(fs *flag.FlagSet, opt *options) {
	fs.StringVar(&opt.backend, "backend", "", "mistral | local (défaut : auto)")
	fs.StringVar(&opt.model, "model", ocr.DefaultModel, "modèle OCR cloud")
	fs.StringVar(&opt.baseURL, "base-url", "", "endpoint OCR (défaut : API publique)")
	fs.StringVar(&opt.env, "env", ".env", "fichier .env à charger")
	fs.StringVar(&opt.logFormat, "log-format", "text", "format des logs : text | json")
	fs.BoolVar(&opt.raw, "raw", false, "ne pas nettoyer le texte OCR")
	fs.BoolVar(&opt.quiet, "quiet", false, "silence des messages de progression")
	fs.BoolVar(&opt.quiet, "q", false, "alias de --quiet")
	fs.BoolVar(&opt.writeSidecar, "write-sidecar-json", false, "écrire un sidecar .ocr.json à côté de chaque PDF réussi")
}
```

- [ ] **Step 5 : Utiliser `registerCommonFlags` dans `parseFileFlags`**

Dans `cmd/pdf2md/main.go`, remplacer le corps de `parseFileFlags` jusqu'au `fs.Parse` par :

```go
func parseFileFlags(args []string) (options, string, error) {
	fs := flag.NewFlagSet("pdf2md", flag.ContinueOnError)
	var opt options
	registerCommonFlags(fs, &opt)
	fs.StringVar(&opt.out, "o", "", "chemin de sortie (- pour stdout) ; défaut : <fichier>.md à côté")
	fs.StringVar(&opt.lang, "lang", "fra", "langue OCR du backend local (P1)")
	fs.StringVar(&opt.pages, "pages", "", "sous-ensemble de pages 1-based (ex. 1-10, 3, 5-) ; mode fichier unique")
	fs.BoolVar(&opt.showVersion, "version", false, "afficher la version et quitter")
	if err := fs.Parse(args); err != nil {
		return opt, "", err
	}
```

(Le reste de la fonction, après `fs.Parse`, est inchangé.)

- [ ] **Step 6 : Utiliser `registerCommonFlags` dans `parseScanFlags`**

Dans `cmd/pdf2md/main.go`, dans `parseScanFlags`, remplacer les neuf enregistrements communs (backend, model, base-url, env, log-format, raw, quiet, q, write-sidecar-json) par un seul appel `registerCommonFlags(fs, &opt)` placé juste après la déclaration de `var excludes multiFlag`. Conserver tels quels les flags propres au scan dans le bloc `if sub == "scan" { ... }` (dont `table-format` à défaut `ocr.DefaultTableFormat` et `batch-concurrency`). Résultat :

```go
func parseScanFlags(sub string, args []string) (options, scanOptions, string, error) {
	fs := flag.NewFlagSet("pdf2md "+sub, flag.ContinueOnError)
	var opt options
	var sopt scanOptions
	var excludes multiFlag
	registerCommonFlags(fs, &opt)
	if sub == "scan" {
		fs.Var(&excludes, "exclude-glob", "motif d'exclusion, répétable")
		fs.BoolVar(&sopt.includeHidden, "include-hidden", false, "inclure les fichiers cachés")
		fs.BoolVar(&sopt.followSymlinks, "follow-symlinks", false, "suivre les liens symboliques")
		fs.BoolVar(&sopt.force, "force", false, "retraiter même si à jour")
		fs.BoolVar(&sopt.dryRun, "dry-run", false, "planifier sans soumettre")
		fs.IntVar(&sopt.maxItems, "max-batch-items", 0, "taille max d'un lot (0 = illimité)")
		fs.DurationVar(&sopt.pollInterval, "poll-interval", 10*time.Second, "fréquence de poll des jobs")
		fs.StringVar(&opt.tableFormat, "table-format", ocr.DefaultTableFormat, "format des tableaux (markdown par défaut)")
		fs.IntVar(&sopt.maxBytes, "max-batch-bytes", 100_000_000, "taille max approximative du JSONL d'un lot, en octets (0 = illimité)")
		fs.IntVar(&sopt.concurrency, "batch-concurrency", 4, "nombre max de lots batch traités concurremment (1 = séquentiel)")
	}
	if err := fs.Parse(args); err != nil {
		return opt, sopt, "", err
	}
	sopt.excludeGlobs = excludes
	rest := fs.Args()
	if len(rest) != 1 {
		fs.Usage()
		return opt, sopt, "", fmt.Errorf("usage : pdf2md %s <répertoire>", sub)
	}
	return opt, sopt, rest[0], nil
}
```

- [ ] **Step 7 : Lancer la suite complète**

Run: `rtk go test -race ./...`
Expected: PASS (les tests de parsing existants, `TestCommonFlagsParsedInBothModes`, et `TestParseScanFlagsConcurrency` couvrent l'iso-comportement).

- [ ] **Step 8 : Vérifier `syscall.SIGTERM` présent**

Run: `rtk grep -n "syscall.SIGTERM" cmd/pdf2md/main.go`
Expected: une occurrence dans `signal.NotifyContext`.

- [ ] **Step 9 : Commit**

```bash
rtk git add cmd/pdf2md/main.go cmd/pdf2md/main_test.go
rtk git commit -m "fix(cmd) : SIGTERM géré (F4), flags communs factorisés (F10)"
```

---

## Task 8 : `--pages` 1-based converti en 0-based (F7)

**Files:**
- Modify: `cmd/pdf2md/main.go` (fonctions de conversion + câblage dans `dispatch`)
- Test: `cmd/pdf2md/main_test.go`

**Interfaces:**
- Produces : `pagesToZeroBased(s string) (string, error)`.

- [ ] **Step 1 : Écrire le test**

Ajouter dans `cmd/pdf2md/main_test.go` :

```go
func TestPagesToZeroBased(t *testing.T) {
	ok := map[string]string{
		"1-10":  "0-9",
		"3":     "2",
		"5-":    "4-",
		"-10":   "-9",
		"1,3,5-7": "0,2,4-6",
	}
	for in, want := range ok {
		got, err := pagesToZeroBased(in)
		if err != nil {
			t.Fatalf("%q: erreur inattendue %v", in, err)
		}
		if got != want {
			t.Fatalf("%q -> %q, attendu %q", in, got, want)
		}
	}
	for _, bad := range []string{"0", "abc", "1,,2", "0-5", "-0", ""} {
		if _, err := pagesToZeroBased(bad); err == nil {
			t.Fatalf("%q aurait dû échouer", bad)
		}
	}
}
```

- [ ] **Step 2 : Lancer le test, vérifier l'échec**

Run: `rtk go test ./cmd/pdf2md/ -run TestPagesToZeroBased`
Expected: échec de compilation (`pagesToZeroBased` indéfini).

- [ ] **Step 3 : Implémenter la conversion**

Dans `cmd/pdf2md/main.go`, ajouter `"strconv"` au bloc d'import, et ajouter :

```go
// pagesToZeroBased convertit une spécification de pages 1-based (saisie
// utilisateur) en 0-based (attendu par l'API Mistral). Jetons séparés par des
// virgules : "N", "N-M", "N-", "-M". Rejette un numéro < 1 ou non numérique.
func pagesToZeroBased(s string) (string, error) {
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		p := strings.TrimSpace(part)
		if p == "" {
			return "", fmt.Errorf("--pages : jeton vide dans %q", s)
		}
		conv, err := convertPageToken(p)
		if err != nil {
			return "", err
		}
		out = append(out, conv)
	}
	return strings.Join(out, ","), nil
}

// convertPageToken convertit un jeton 1-based unique (page ou plage) en 0-based.
func convertPageToken(tok string) (string, error) {
	if !strings.Contains(tok, "-") {
		return decr1(tok)
	}
	a, b, _ := strings.Cut(tok, "-")
	var lo, hi string
	var err error
	if a != "" {
		if lo, err = decr1(a); err != nil {
			return "", err
		}
	}
	if b != "" {
		if hi, err = decr1(b); err != nil {
			return "", err
		}
	}
	return lo + "-" + hi, nil
}

// decr1 décrémente un entier 1-based (>= 1) de 1 et renvoie sa forme 0-based.
func decr1(s string) (string, error) {
	n, err := strconv.Atoi(s)
	if err != nil {
		return "", fmt.Errorf("--pages : numéro de page invalide %q", s)
	}
	if n < 1 {
		return "", fmt.Errorf("--pages : les pages sont 1-based, %q invalide", s)
	}
	return strconv.Itoa(n - 1), nil
}
```

- [ ] **Step 4 : Lancer le test, vérifier qu'il passe**

Run: `rtk go test ./cmd/pdf2md/ -run TestPagesToZeroBased`
Expected: PASS.

- [ ] **Step 5 : Câbler la conversion dans `dispatch` (mode fichier unique)**

Dans `cmd/pdf2md/main.go`, fonction `dispatch`, dans la branche mode fichier unique, juste après le bloc `if opt.showVersion { ... }` et avant `setupLogger`, insérer :

```go
	if opt.pages != "" {
		conv, err := pagesToZeroBased(opt.pages)
		if err != nil {
			return 1, err
		}
		opt.pages = conv
	}
```

- [ ] **Step 6 : Suite complète**

Run: `rtk go test -race ./...`
Expected: PASS.

- [ ] **Step 7 : Vérifier le format et le vet**

Run: `rtk gofmt -l cmd/pdf2md/ internal/ && rtk go vet ./...`
Expected: aucune sortie de `gofmt`, `go vet` sans erreur.

- [ ] **Step 8 : Commit**

```bash
rtk git add cmd/pdf2md/main.go cmd/pdf2md/main_test.go
rtk git commit -m "fix(cmd) : --pages 1-based converti en 0-based (F7)"
```

---

## Couverture des findings

| Finding | Task | Vérification |
|---|---|---|
| F1 sortie batch tronquée | 5 | `TestParseBatchOutputStreamsAllLines` |
| F2 message d'erreur batch | 5 | `TestParseBatchOutputCapturesHTTPError` |
| F3 glob invalide | 2 | `TestWalkRejectsBadGlob` |
| F4 SIGTERM | 7 | revue + grep `syscall.SIGTERM` |
| F5 sidecar HTML | 4 | `TestSidecarNoHTMLEscape` |
| F6 résultat vide | 6 | `TestRunScanEmptyResultIsFailure`, `TestRunFileEmptyResultErrors` |
| F7 pages 1-based | 8 | `TestPagesToZeroBased` |
| F8 nbPages vide | 3 | `TestNbPages` |
| F9 sha256 sans relecture | 4 | `TestSidecarUsesProvidedHash`, `TestSidecarFallbackReadsFile` |
| F10 flags communs | 7 | `TestCommonFlagsParsedInBothModes` |
| F11 défauts dupliqués | 1 | `TestDefaultsFromConsts` |
| F12 stripExt | 2 | `TestStripExtPaths` |
