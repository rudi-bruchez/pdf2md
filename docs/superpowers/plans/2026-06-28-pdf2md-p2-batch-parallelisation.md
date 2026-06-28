# pdf2md P2 : parallélisation des lots batch — plan d'implémentation

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Remplacer la boucle séquentielle de soumission des lots de `runScan` par un pool de workers borné, concurrent-safe, tolérant aux échecs, intégrant quatre findings d'orchestration de la revue xhigh.

**Architecture:** Extraction de l'orchestration scan dans `cmd/pdf2md/scan.go`. Un orchestrateur `scanRun` (mutex + map des jobs en vol + compteurs) persiste le journal multi-jobs à chaque mutation. `processChunks` lance une goroutine par lot, bornée par un sémaphore de capacité K. Les échecs de lot sont tolérés (comptés `failed`, `.ocr.err.txt`), l'interruption préserve le journal. `runResume` devient tolérant et réutilise le même orchestrateur.

**Tech Stack:** Go 1.26, stdlib uniquement (`sync`, `context`, `log/slog`, `flag`). Module `pachadata.com/pdf2md/v2`.

## Global Constraints

- Stdlib uniquement, aucune dépendance tierce (copier plutôt que dépendre).
- Commentaires et chaînes utilisateur en français.
- Jamais de log de la clé API ni de payload base64.
- Secrets via `.env` / `os.Getenv`, jamais en dur.
- Le découpage des lots (`ChunkBySize`) reste déterministe ; les totaux agrégés restent déterministes quel que soit l'entrelacement.
- Le mode fichier unique et le backend local ne sont pas touchés.
- SIGTERM hors périmètre (finding F4, backlog) : `main` reste sur `os.Interrupt` seul.
- Tous les tests passent avec `-race` : `go test -race ./...`.

---

## File Structure

- `cmd/pdf2md/main.go` (modifié) : garde `dispatch`, le parsing des flags (`parseFileFlags`, `parseScanFlags`, `multiFlag`), `runFile`, `buildBackend`, `selectBackend`, `ocrOptions`, le logger, et les helpers d'écriture voisine (`writeSidecarFile`, `writeErrorFile`, `removeStaleError`). Perd l'orchestration scan et l'import `internal/batch`.
- `cmd/pdf2md/scan.go` (créé) : `scanOptions`, `summary`, `pollFunc`, `pollUntilDone`, `runScan`, `runResume`, `writeResults`, plus les nouveaux `scanRun` (+ méthodes) et `processChunks`.
- `cmd/pdf2md/main_test.go` (modifié) : tests existants conservés ; `TestRunScanImplicitResumeDoesNotResubmit` mis à jour pour la sémantique sans double comptage.
- `cmd/pdf2md/scan_test.go` (créé) : tests de l'orchestrateur, du pool borné, de la tolérance aux échecs, de la garde `OutputFileID`, de l'interruption, du drainage et du journal corrompu.

---

## Task 1 : Extraire l'orchestration scan dans `scan.go` (déplacement pur)

Déplacement sans changement de logique. Le filet de sécurité est la suite de tests existante : elle doit passer à l'identique.

**Files:**
- Create: `cmd/pdf2md/scan.go`
- Modify: `cmd/pdf2md/main.go` (retirer les fonctions déplacées et l'import `internal/batch`)

**Interfaces:**
- Produces (inchangé, simplement relocalisé) :
  - `type scanOptions struct { excludeGlobs []string; includeHidden, followSymlinks, force, dryRun bool; maxItems, maxBytes int; pollInterval time.Duration }`
  - `type summary struct { discovered, skipped, submitted, succeeded, failed int }`
  - `type pollFunc func(ctx context.Context, b ocr.BatchBackend, h ocr.BatchHandle, interval time.Duration) (ocr.BatchStatus, error)`
  - `func pollUntilDone(...) (ocr.BatchStatus, error)`
  - `func runScan(ctx, b, root, opt, sopt, poll) (summary, error)`
  - `func runResume(ctx, b, root, opt, poll) (summary, error)`
  - `func writeResults(ctx, b, h, opt) (succeeded, failed int, err error)`

- [ ] **Step 1 : Créer `cmd/pdf2md/scan.go` avec les définitions déplacées**

Couper depuis `cmd/pdf2md/main.go` (lignes 363-572 actuelles) les définitions `scanOptions`, `summary`, `pollFunc`, `pollUntilDone`, `runResume`, `runScan`, `writeResults`, et les coller dans le nouveau fichier sous cet en-tête :

```go
// Orchestration du mode scan/resume : découverte, classification, soumission par
// lots, polling, écriture des .md voisins, et journal transitoire des jobs en vol.
package main

import (
	"context"
	"fmt"
	"time"

	"pachadata.com/pdf2md/v2/internal/atomic"
	"pachadata.com/pdf2md/v2/internal/batch"
	"pachadata.com/pdf2md/v2/internal/clean"
	"pachadata.com/pdf2md/v2/internal/discovery"
	"pachadata.com/pdf2md/v2/internal/ocr"
)
```

Coller ensuite, sans aucune modification, le corps des fonctions et types listés ci-dessus (tels qu'ils existent actuellement dans `main.go`).

- [ ] **Step 2 : Retirer ces définitions de `main.go` et nettoyer l'import `batch`**

Dans `cmd/pdf2md/main.go`, supprimer les définitions désormais dans `scan.go`, puis retirer la ligne d'import devenue inutile :

```go
	"pachadata.com/pdf2md/v2/internal/batch"
```

(`main.go` n'utilise plus `internal/batch` ; les autres imports restent.)

- [ ] **Step 3 : Vérifier la compilation**

Run: `rtk go build ./...`
Expected: succès, aucune erreur d'import inutilisé.

- [ ] **Step 4 : Vérifier que les tests existants passent inchangés**

Run: `rtk go test -race ./...`
Expected: PASS (tous les paquets, dont `cmd/pdf2md`).

- [ ] **Step 5 : Vérifier le format**

Run: `rtk gofmt -l cmd/pdf2md/`
Expected: aucune sortie (fichiers déjà formatés).

- [ ] **Step 6 : Commit**

```bash
rtk git add cmd/pdf2md/main.go cmd/pdf2md/scan.go
rtk git commit -m "refactor(cmd) : extraire l'orchestration scan dans scan.go"
```

---

## Task 2 : Flag `--batch-concurrency` et champ `scanOptions.concurrency`

**Files:**
- Modify: `cmd/pdf2md/scan.go` (champ `concurrency` dans `scanOptions`)
- Modify: `cmd/pdf2md/main.go` (`parseScanFlags`, enregistrement du flag, scan uniquement)
- Test: `cmd/pdf2md/main_test.go`

**Interfaces:**
- Produces : `scanOptions.concurrency int` (lu par `processChunks` en Task 4 ; 0 ou négatif = séquentiel, normalisé en Task 4 ; défaut CLI 4).

- [ ] **Step 1 : Écrire le test du flag**

Ajouter dans `cmd/pdf2md/main_test.go` :

```go
func TestParseScanFlagsConcurrency(t *testing.T) {
	_, sopt, _, err := parseScanFlags("scan", []string{"--batch-concurrency", "8", "/tmp"})
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if sopt.concurrency != 8 {
		t.Fatalf("concurrency = %d, attendu 8", sopt.concurrency)
	}
	_, def, _, err := parseScanFlags("scan", []string{"/tmp"})
	if err != nil {
		t.Fatalf("parse défaut: %v", err)
	}
	if def.concurrency != 4 {
		t.Fatalf("défaut concurrency = %d, attendu 4", def.concurrency)
	}
}
```

- [ ] **Step 2 : Lancer le test, vérifier qu'il échoue**

Run: `rtk go test ./cmd/pdf2md/ -run TestParseScanFlagsConcurrency`
Expected: échec de compilation (`sopt.concurrency` n'existe pas).

- [ ] **Step 3 : Ajouter le champ à `scanOptions`**

Dans `cmd/pdf2md/scan.go`, ajouter le champ à la struct `scanOptions` :

```go
type scanOptions struct {
	excludeGlobs   []string
	includeHidden  bool
	followSymlinks bool
	force          bool
	dryRun         bool
	maxItems       int
	maxBytes       int // borne de taille approximative du JSONL d'un lot (octets) ; 0 = illimité
	concurrency    int // nombre max de lots traités concurremment ; <= 0 = séquentiel
	pollInterval   time.Duration
}
```

- [ ] **Step 4 : Enregistrer le flag (mode scan uniquement)**

Dans `cmd/pdf2md/main.go`, fonction `parseScanFlags`, à l'intérieur du bloc `if sub == "scan" { ... }`, ajouter :

```go
		fs.IntVar(&sopt.concurrency, "batch-concurrency", 4, "nombre max de lots batch traités concurremment (1 = séquentiel)")
```

- [ ] **Step 5 : Lancer le test, vérifier qu'il passe**

Run: `rtk go test ./cmd/pdf2md/ -run TestParseScanFlagsConcurrency`
Expected: PASS.

- [ ] **Step 6 : Commit**

```bash
rtk git add cmd/pdf2md/main.go cmd/pdf2md/scan.go cmd/pdf2md/main_test.go
rtk git commit -m "feat(scan) : flag --batch-concurrency (defaut 4)"
```

---

## Task 3 : Orchestrateur `scanRun` et journal multi-jobs concurrent-safe

L'orchestrateur tient l'ensemble des handles en vol sous mutex et persiste le journal à chaque mutation (`add` à la soumission, `done` à l'état terminal, suppression du fichier quand vide). Il porte aussi les compteurs et le helper `failChunk`.

**Files:**
- Modify: `cmd/pdf2md/scan.go` (ajout du type `scanRun` et de ses méthodes)
- Test: `cmd/pdf2md/scan_test.go` (créé)

**Interfaces:**
- Consumes : `version` (const de `main.go`), `writeErrorFile` (helper de `main.go`), `batch.Save`/`batch.Remove`/`batch.Load`, `batch.Journal`, `ocr.BatchHandle`, `ocr.Job`.
- Produces :
  - `type scanRun struct { mu sync.Mutex; root string; opt options; sum summary; inflight map[string]ocr.BatchHandle; interrupted bool }`
  - `func newScanRun(root string, opt options) *scanRun`
  - `func (r *scanRun) addJob(h ocr.BatchHandle) error`
  - `func (r *scanRun) doneJob(jobID string) error`
  - `func (r *scanRun) persistLocked() error`
  - `func (r *scanRun) addSubmitted(n int)`
  - `func (r *scanRun) addResults(s, f int)`
  - `func (r *scanRun) markInterrupted()`
  - `func (r *scanRun) wasInterrupted() bool`
  - `func (r *scanRun) failChunk(chunk []ocr.Job, msg string)`

- [ ] **Step 1 : Écrire les tests de l'orchestrateur**

Créer `cmd/pdf2md/scan_test.go` :

```go
package main

import (
	"os"
	"path/filepath"
	"testing"

	"pachadata.com/pdf2md/v2/internal/batch"
	"pachadata.com/pdf2md/v2/internal/ocr"
)

func TestScanRunJournalLifecycle(t *testing.T) {
	root := t.TempDir()
	r := newScanRun(root, options{model: "m"})

	h1 := ocr.BatchHandle{JobID: "a", Mapping: map[string]string{"c1": "p1"}}
	h2 := ocr.BatchHandle{JobID: "b", Mapping: map[string]string{"c2": "p2"}}
	if err := r.addJob(h1); err != nil {
		t.Fatalf("addJob h1: %v", err)
	}
	if err := r.addJob(h2); err != nil {
		t.Fatalf("addJob h2: %v", err)
	}

	jr, ok, err := batch.Load(root)
	if err != nil || !ok {
		t.Fatalf("Load après 2 add: ok=%v err=%v", ok, err)
	}
	if len(jr.Jobs) != 2 {
		t.Fatalf("journal contient %d jobs, attendu 2", len(jr.Jobs))
	}

	if err := r.doneJob("a"); err != nil {
		t.Fatalf("doneJob a: %v", err)
	}
	jr, ok, _ = batch.Load(root)
	if !ok || len(jr.Jobs) != 1 {
		t.Fatalf("après doneJob a: ok=%v jobs=%d, attendu 1", ok, len(jr.Jobs))
	}

	if err := r.doneJob("b"); err != nil {
		t.Fatalf("doneJob b: %v", err)
	}
	if _, ok, _ := batch.Load(root); ok {
		t.Fatal("le journal aurait dû être supprimé quand vide")
	}
}

func TestScanRunFailChunk(t *testing.T) {
	root := t.TempDir()
	r := newScanRun(root, options{})
	pdf := filepath.Join(root, "x.pdf")

	r.failChunk([]ocr.Job{{CustomID: "c", Path: pdf}}, "boom")

	if r.sum.failed != 1 {
		t.Fatalf("failed = %d, attendu 1", r.sum.failed)
	}
	b, err := os.ReadFile(filepath.Join(root, "x.ocr.err.txt"))
	if err != nil {
		t.Fatalf("err.txt manquant: %v", err)
	}
	if want := "boom"; !contains(string(b), want) {
		t.Fatalf("err.txt = %q, doit contenir %q", b, want)
	}
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub || index(s, sub) >= 0)
}

func index(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
```

- [ ] **Step 2 : Lancer les tests, vérifier l'échec**

Run: `rtk go test ./cmd/pdf2md/ -run TestScanRun`
Expected: échec de compilation (`newScanRun`, `scanRun` indéfinis).

- [ ] **Step 3 : Ajouter l'import `sync` et le type `scanRun`**

Dans `cmd/pdf2md/scan.go`, ajouter `"sync"` au bloc d'import, puis ajouter en fin de fichier :

```go
// scanRun porte l'état partagé d'un run de scan parallélisé : compteurs du
// résumé, ensemble des jobs batch en vol (pour le journal), et drapeau
// d'interruption. Toutes les mutations passent par le mutex.
type scanRun struct {
	mu          sync.Mutex
	root        string
	opt         options
	sum         summary
	inflight    map[string]ocr.BatchHandle
	interrupted bool
}

func newScanRun(root string, opt options) *scanRun {
	return &scanRun{root: root, opt: opt, inflight: map[string]ocr.BatchHandle{}}
}

// addJob enregistre un handle soumis et réécrit le journal.
func (r *scanRun) addJob(h ocr.BatchHandle) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.inflight[h.JobID] = h
	return r.persistLocked()
}

// doneJob retire un handle terminé (succès ou échec) et réécrit le journal,
// ou supprime le fichier s'il ne reste aucun job en vol.
func (r *scanRun) doneJob(jobID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.inflight, jobID)
	return r.persistLocked()
}

// persistLocked écrit le journal (mutex tenu). Vide => suppression du fichier.
func (r *scanRun) persistLocked() error {
	if len(r.inflight) == 0 {
		return batch.Remove(r.root)
	}
	jr := batch.Journal{
		ToolVersion: version,
		Model:       r.opt.model,
		BaseURL:     r.opt.baseURL,
		Jobs:        make([]ocr.BatchHandle, 0, len(r.inflight)),
	}
	for _, h := range r.inflight {
		jr.Jobs = append(jr.Jobs, h)
	}
	return batch.Save(r.root, jr)
}

func (r *scanRun) addSubmitted(n int) {
	r.mu.Lock()
	r.sum.submitted += n
	r.mu.Unlock()
}

func (r *scanRun) addResults(s, f int) {
	r.mu.Lock()
	r.sum.succeeded += s
	r.sum.failed += f
	r.mu.Unlock()
}

func (r *scanRun) markInterrupted() {
	r.mu.Lock()
	r.interrupted = true
	r.mu.Unlock()
}

func (r *scanRun) wasInterrupted() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.interrupted
}

// failChunk compte chaque document d'un lot en échec et écrit un .ocr.err.txt.
func (r *scanRun) failChunk(chunk []ocr.Job, msg string) {
	for _, jb := range chunk {
		writeErrorFile(jb.Path, msg)
	}
	r.mu.Lock()
	r.sum.failed += len(chunk)
	r.mu.Unlock()
}
```

- [ ] **Step 4 : Lancer les tests, vérifier qu'ils passent**

Run: `rtk go test -race ./cmd/pdf2md/ -run TestScanRun`
Expected: PASS.

- [ ] **Step 5 : Vérifier que tout compile et passe**

Run: `rtk go test -race ./...`
Expected: PASS.

- [ ] **Step 6 : Commit**

```bash
rtk git add cmd/pdf2md/scan.go cmd/pdf2md/scan_test.go
rtk git commit -m "feat(scan) : orchestrateur scanRun et journal multi-jobs concurrent-safe"
```

---

## Task 4 : Pool de workers borné `processChunks`, câblé dans `runScan`

Remplace la boucle séquentielle de `runScan` par un pool borné. Chaque lot a sa goroutine `SubmitBatch → poll → écrire`, bornée par un sémaphore de capacité K. Échec de lot toléré via `failChunk` ; garde `OutputFileID` vide ; interruption préservant le journal.

**Files:**
- Modify: `cmd/pdf2md/scan.go` (ajout `processChunks` et `(*scanRun).processOne` ; réécriture de la boucle de `runScan`)
- Test: `cmd/pdf2md/scan_test.go`

**Interfaces:**
- Consumes : `scanRun` et ses méthodes (Task 3), `writeResults`, `ocrOptions` (main.go), `pollFunc`.
- Produces :
  - `func processChunks(ctx context.Context, b ocr.BatchBackend, root string, chunks [][]ocr.Job, opt options, sopt scanOptions, poll pollFunc) (summary, error)`
  - `func (r *scanRun) processOne(ctx context.Context, b ocr.BatchBackend, chunk []ocr.Job, sopt scanOptions, poll pollFunc)`

- [ ] **Step 1 : Écrire les tests du pool (bornage, FAILED toléré, garde OutputFileID, interruption)**

Ajouter à `cmd/pdf2md/scan_test.go` les fakes et tests suivants :

```go
import (
	"context"
	"strings"
	"sync"
	"time"
)
// (fusionner ces imports avec ceux déjà présents dans le fichier)

// countingBatch instrumente SubmitBatch pour mesurer le parallélisme observé.
type countingBatch struct {
	allBackend
	mu      sync.Mutex
	active  int
	maxSeen int
}

func (c *countingBatch) SubmitBatch(ctx context.Context, jobs []ocr.Job, opt ocr.Options) (ocr.BatchHandle, error) {
	c.mu.Lock()
	c.active++
	if c.active > c.maxSeen {
		c.maxSeen = c.active
	}
	c.mu.Unlock()
	time.Sleep(20 * time.Millisecond)
	c.mu.Lock()
	c.active--
	c.mu.Unlock()
	return c.allBackend.SubmitBatch(ctx, jobs, opt)
}

func TestProcessChunksBoundsConcurrency(t *testing.T) {
	root := t.TempDir()
	for _, n := range []string{"a", "b", "c", "d"} {
		os.WriteFile(filepath.Join(root, n+".pdf"), []byte("%PDF"), 0o644)
	}
	cb := &countingBatch{allBackend: allBackend{md: "X"}}
	// maxItems 1 => un lot par PDF ; concurrency 2 => au plus 2 en vol.
	sum, err := runScan(context.Background(), cb, root,
		options{}, scanOptions{maxItems: 1, concurrency: 2}, immediatePoll)
	if err != nil {
		t.Fatalf("runScan: %v", err)
	}
	if sum.succeeded != 4 {
		t.Fatalf("succeeded = %d, attendu 4", sum.succeeded)
	}
	cb.mu.Lock()
	max := cb.maxSeen
	cb.mu.Unlock()
	if max > 2 {
		t.Fatalf("parallélisme observé %d, ne doit pas dépasser 2", max)
	}
	if max < 2 {
		t.Fatalf("parallélisme observé %d, attendu au moins 2 (les lots doivent se recouvrir)", max)
	}
	if _, ok, _ := batch.Load(root); ok {
		t.Fatal("le journal aurait dû être supprimé en fin de run")
	}
}

// selectiveBatch fait échouer au poll tout lot dont un chemin contient failSubstr.
type selectiveBatch struct {
	failSubstr string
}

func (selectiveBatch) Convert(context.Context, string, ocr.Options) (ocr.Result, error) {
	return ocr.Result{}, nil
}
func (s selectiveBatch) SubmitBatch(_ context.Context, jobs []ocr.Job, _ ocr.Options) (ocr.BatchHandle, error) {
	mapping := map[string]string{}
	id := "job-ok"
	for _, j := range jobs {
		mapping[j.CustomID] = j.Path
		if strings.Contains(j.Path, s.failSubstr) {
			id = "job-fail"
		}
	}
	return ocr.BatchHandle{JobID: id, OutputFileID: "out", Mapping: mapping}, nil
}
func (selectiveBatch) PollBatch(_ context.Context, h ocr.BatchHandle) (ocr.BatchStatus, error) {
	if h.JobID == "job-fail" {
		return ocr.BatchStatus{State: ocr.BatchFailed}, nil
	}
	return ocr.BatchStatus{State: ocr.BatchSuccess, OutputFileID: "out"}, nil
}
func (selectiveBatch) FetchResults(_ context.Context, h ocr.BatchHandle) ([]ocr.BatchResult, error) {
	var out []ocr.BatchResult
	for id := range h.Mapping {
		out = append(out, ocr.BatchResult{CustomID: id, Result: ocr.Result{Markdown: "OK", PageCount: 1}})
	}
	return out, nil
}

func TestProcessChunksTolerateFailedChunk(t *testing.T) {
	root := t.TempDir()
	good := filepath.Join(root, "good.pdf")
	bad := filepath.Join(root, "bad.pdf")
	os.WriteFile(good, []byte("%PDF"), 0o644)
	os.WriteFile(bad, []byte("%PDF"), 0o644)

	fb := selectiveBatch{failSubstr: "bad"}
	sum, err := runScan(context.Background(), fb, root,
		options{}, scanOptions{maxItems: 1, concurrency: 2}, immediatePoll)
	if err != nil {
		t.Fatalf("runScan ne doit pas renvoyer d'erreur fatale: %v", err)
	}
	if sum.succeeded != 1 || sum.failed != 1 {
		t.Fatalf("résumé = %+v, attendu succeeded=1 failed=1", sum)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "good.md")); string(b) != "OK\n" {
		t.Fatalf("good.md = %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "bad.ocr.err.txt")); len(b) == 0 {
		t.Fatal("bad.ocr.err.txt manquant ou vide")
	}
	if _, ok, _ := batch.Load(root); ok {
		t.Fatal("le journal aurait dû être supprimé (tous les lots terminés)")
	}
}

// noOutputBatch renvoie SUCCESS mais sans OutputFileID, et signale tout appel à
// FetchResults (qui ne doit pas avoir lieu).
type noOutputBatch struct {
	mu      sync.Mutex
	fetched bool
}

func (*noOutputBatch) Convert(context.Context, string, ocr.Options) (ocr.Result, error) {
	return ocr.Result{}, nil
}
func (*noOutputBatch) SubmitBatch(_ context.Context, jobs []ocr.Job, _ ocr.Options) (ocr.BatchHandle, error) {
	mapping := map[string]string{}
	for _, j := range jobs {
		mapping[j.CustomID] = j.Path
	}
	return ocr.BatchHandle{JobID: "job", OutputFileID: "", Mapping: mapping}, nil
}
func (*noOutputBatch) PollBatch(context.Context, ocr.BatchHandle) (ocr.BatchStatus, error) {
	return ocr.BatchStatus{State: ocr.BatchSuccess, OutputFileID: ""}, nil
}
func (n *noOutputBatch) FetchResults(context.Context, ocr.BatchHandle) ([]ocr.BatchResult, error) {
	n.mu.Lock()
	n.fetched = true
	n.mu.Unlock()
	return nil, nil
}

func TestProcessChunksEmptyOutputGuard(t *testing.T) {
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "a.pdf"), []byte("%PDF"), 0o644)

	nb := &noOutputBatch{}
	sum, err := runScan(context.Background(), nb, root,
		options{}, scanOptions{concurrency: 1}, immediatePoll)
	if err != nil {
		t.Fatalf("runScan: %v", err)
	}
	if sum.failed != 1 || sum.succeeded != 0 {
		t.Fatalf("résumé = %+v, attendu failed=1 succeeded=0", sum)
	}
	nb.mu.Lock()
	fetched := nb.fetched
	nb.mu.Unlock()
	if fetched {
		t.Fatal("FetchResults n'aurait pas dû être appelé avec un OutputFileID vide")
	}
	if b, _ := os.ReadFile(filepath.Join(root, "a.ocr.err.txt")); len(b) == 0 {
		t.Fatal("a.ocr.err.txt manquant")
	}
}

func TestProcessChunksInterruptionPreservesJournal(t *testing.T) {
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "a.pdf"), []byte("%PDF"), 0o644)

	ctx, cancel := context.WithCancel(context.Background())
	// Le poll annule le contexte puis renvoie l'erreur de contexte : simule
	// un Ctrl-C survenu après la soumission.
	poll := func(pctx context.Context, b ocr.BatchBackend, h ocr.BatchHandle, _ time.Duration) (ocr.BatchStatus, error) {
		cancel()
		return ocr.BatchStatus{}, context.Canceled
	}

	fb := allBackend{md: "X"}
	_, err := runScan(ctx, fb, root, options{}, scanOptions{concurrency: 1}, poll)
	if err == nil {
		t.Fatal("une interruption doit renvoyer une erreur (code 1)")
	}
	jr, ok, lerr := batch.Load(root)
	if lerr != nil || !ok {
		t.Fatalf("le journal des jobs en vol doit être préservé: ok=%v err=%v", ok, lerr)
	}
	if len(jr.Jobs) != 1 {
		t.Fatalf("journal contient %d jobs, attendu 1", len(jr.Jobs))
	}
	if _, err := os.Stat(filepath.Join(root, "a.md")); !os.IsNotExist(err) {
		t.Fatal("aucun .md ne doit être écrit après interruption au poll")
	}
}
```

- [ ] **Step 2 : Lancer les tests, vérifier l'échec**

Run: `rtk go test ./cmd/pdf2md/ -run TestProcessChunks`
Expected: échec de compilation (`processChunks` indéfini) ou échecs d'assertion.

- [ ] **Step 3 : Ajouter `processChunks` et `processOne`, ajouter l'import `log/slog`**

Dans `cmd/pdf2md/scan.go`, ajouter `"log/slog"` et `"sync"` au bloc d'import (si `sync` n'y est pas déjà via Task 3), puis ajouter :

```go
// processChunks traite les lots concurremment via un pool borné par K
// (sopt.concurrency, <= 0 => 1). Chaque lot a sa goroutine ; le sémaphore borne
// le nombre de lots réellement en vol. Renvoie le résumé agrégé ; renvoie
// l'erreur de contexte (et préserve le journal) si une interruption survient.
func processChunks(ctx context.Context, b ocr.BatchBackend, root string, chunks [][]ocr.Job, opt options, sopt scanOptions, poll pollFunc) (summary, error) {
	r := newScanRun(root, opt)
	k := sopt.concurrency
	if k <= 0 {
		k = 1
	}
	sem := make(chan struct{}, k)
	var wg sync.WaitGroup
	for _, chunk := range chunks {
		wg.Add(1)
		go func(chunk []ocr.Job) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				r.markInterrupted()
				return
			}
			defer func() { <-sem }()
			r.processOne(ctx, b, chunk, sopt, poll)
		}(chunk)
	}
	wg.Wait()
	if r.wasInterrupted() {
		return r.sum, ctx.Err()
	}
	return r.sum, nil
}

// processOne soumet un lot, poll jusqu'au terminal, écrit les .md. Tolérant :
// un lot en échec (submit, poll, état non-succès, sortie indisponible) compte
// failed + .ocr.err.txt sans faire tomber les autres. Une interruption laisse
// le handle dans le journal pour la reprise.
func (r *scanRun) processOne(ctx context.Context, b ocr.BatchBackend, chunk []ocr.Job, sopt scanOptions, poll pollFunc) {
	h, err := b.SubmitBatch(ctx, chunk, ocrOptions(r.opt))
	if err != nil {
		if ctx.Err() != nil {
			r.markInterrupted()
			return
		}
		r.failChunk(chunk, fmt.Sprintf("soumission du lot impossible : %v", err))
		return
	}
	r.addSubmitted(len(chunk))
	if err := r.addJob(h); err != nil {
		slog.Warn("écriture du journal impossible", "err", err)
	}

	st, err := poll(ctx, b, h, sopt.pollInterval)
	if err != nil {
		if ctx.Err() != nil {
			r.markInterrupted() // handle laissé dans le journal pour la reprise
			return
		}
		_ = r.doneJob(h.JobID)
		r.failChunk(chunk, fmt.Sprintf("poll du job %s : %v", h.JobID, err))
		return
	}
	if st.State != ocr.BatchSuccess {
		_ = r.doneJob(h.JobID)
		r.failChunk(chunk, fmt.Sprintf("job batch %s en échec (%s)", h.JobID, st.State))
		return
	}

	h.OutputFileID = st.OutputFileID
	if h.OutputFileID == "" {
		_ = r.doneJob(h.JobID)
		r.failChunk(chunk, fmt.Sprintf("job batch %s : sortie indisponible (OutputFileID vide)", h.JobID))
		return
	}

	s, f, err := writeResults(ctx, b, h, r.opt)
	if err != nil {
		if ctx.Err() != nil {
			r.markInterrupted()
			return
		}
		_ = r.doneJob(h.JobID)
		r.failChunk(chunk, fmt.Sprintf("récupération du lot %s : %v", h.JobID, err))
		return
	}
	r.addResults(s, f)
	_ = r.doneJob(h.JobID)
}
```

- [ ] **Step 4 : Réécrire la boucle de soumission de `runScan` pour déléguer à `processChunks`**

Dans `cmd/pdf2md/scan.go`, remplacer le bloc actuel (depuis `jobs := batch.PlanJobs(...)` jusqu'au `return sum, nil` final) par :

```go
	jobs := batch.PlanJobs(root, todo)
	chunks := batch.ChunkBySize(jobs, sopt.maxItems, sopt.maxBytes)
	cs, err := processChunks(ctx, b, root, chunks, opt, sopt, poll)
	if err != nil {
		return sum, err
	}
	sum.submitted += cs.submitted
	sum.succeeded += cs.succeeded
	sum.failed += cs.failed
	return sum, nil
}
```

(La classification et la reprise implicite au-dessus restent inchangées pour l'instant ; elles seront révisées en Task 5.)

- [ ] **Step 5 : Lancer les nouveaux tests**

Run: `rtk go test -race ./cmd/pdf2md/ -run TestProcessChunks`
Expected: PASS (les quatre tests).

- [ ] **Step 6 : Lancer toute la suite (non-régression)**

Run: `rtk go test -race ./...`
Expected: PASS.

- [ ] **Step 7 : Commit**

```bash
rtk git add cmd/pdf2md/scan.go cmd/pdf2md/scan_test.go
rtk git commit -m "feat(scan) : pool de workers borne processChunks, tolerant aux echecs"
```

---

## Task 5 : `runResume` tolérant, drainage indépendant de `--force`, journal corrompu

Intègre les findings #2 (pas de double comptage), #5 (garde `OutputFileID` aussi en reprise), #9 (drainage même avec `--force`), #12 (journal corrompu signalé, supprimé, scan poursuivi). Réécrit `runResume` en tolérant et séquentiel, réutilisant `scanRun`.

**Files:**
- Modify: `cmd/pdf2md/scan.go` (`runResume`, le drainage en tête de `runScan`, ajout `(*scanRun).failHandle`)
- Test: `cmd/pdf2md/scan_test.go` (nouveaux cas)
- Modify: `cmd/pdf2md/main_test.go` (`TestRunScanImplicitResumeDoesNotResubmit` mis à jour)

**Interfaces:**
- Produces : `func (r *scanRun) failHandle(h ocr.BatchHandle, msg string)`
- Modifie : `runResume` reste `func(ctx, b, root, opt, poll) (summary, error)` (signature inchangée).

- [ ] **Step 1 : Écrire les tests (reprise tolérante, drainage avec --force, journal corrompu, pas de double comptage)**

Ajouter à `cmd/pdf2md/scan_test.go` :

```go
// resumeMixed : un job réussit (FetchResults ok), l'autre est FAILED au poll.
type resumeMixed struct{}

func (resumeMixed) Convert(context.Context, string, ocr.Options) (ocr.Result, error) {
	return ocr.Result{}, nil
}
func (resumeMixed) SubmitBatch(context.Context, []ocr.Job, ocr.Options) (ocr.BatchHandle, error) {
	return ocr.BatchHandle{}, nil
}
func (resumeMixed) PollBatch(_ context.Context, h ocr.BatchHandle) (ocr.BatchStatus, error) {
	if h.JobID == "fail" {
		return ocr.BatchStatus{State: ocr.BatchFailed}, nil
	}
	return ocr.BatchStatus{State: ocr.BatchSuccess, OutputFileID: "out"}, nil
}
func (resumeMixed) FetchResults(_ context.Context, h ocr.BatchHandle) ([]ocr.BatchResult, error) {
	var out []ocr.BatchResult
	for id := range h.Mapping {
		out = append(out, ocr.BatchResult{CustomID: id, Result: ocr.Result{Markdown: "OK", PageCount: 1}})
	}
	return out, nil
}

func TestRunResumeTolerant(t *testing.T) {
	root := t.TempDir()
	okPDF := filepath.Join(root, "ok.pdf")
	failPDF := filepath.Join(root, "fail.pdf")
	os.WriteFile(okPDF, []byte("%PDF"), 0o644)
	os.WriteFile(failPDF, []byte("%PDF"), 0o644)

	jr := batch.Journal{
		ToolVersion: version,
		Jobs: []ocr.BatchHandle{
			{JobID: "ok", OutputFileID: "out", Mapping: map[string]string{batch.CustomID(root, okPDF): okPDF}},
			{JobID: "fail", Mapping: map[string]string{batch.CustomID(root, failPDF): failPDF}},
		},
	}
	if err := batch.Save(root, jr); err != nil {
		t.Fatalf("Save: %v", err)
	}

	sum, err := runResume(context.Background(), resumeMixed{}, root, options{}, immediatePoll)
	if err != nil {
		t.Fatalf("runResume tolérant ne doit pas échouer: %v", err)
	}
	if sum.succeeded != 1 || sum.failed != 1 {
		t.Fatalf("résumé = %+v, attendu succeeded=1 failed=1", sum)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "ok.md")); string(b) != "OK\n" {
		t.Fatalf("ok.md = %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "fail.ocr.err.txt")); len(b) == 0 {
		t.Fatal("fail.ocr.err.txt manquant")
	}
	if _, ok, _ := batch.Load(root); ok {
		t.Fatal("journal non supprimé après reprise complète")
	}
}

func TestRunScanDrainsJournalEvenWithForce(t *testing.T) {
	root := t.TempDir()
	pdf := filepath.Join(root, "a.pdf")
	os.WriteFile(pdf, []byte("%PDF"), 0o644)

	cid := batch.CustomID(root, pdf)
	jr := batch.Journal{
		ToolVersion: version,
		Jobs: []ocr.BatchHandle{{
			JobID: "job", OutputFileID: "out",
			Mapping: map[string]string{cid: pdf},
		}},
	}
	if err := batch.Save(root, jr); err != nil {
		t.Fatalf("Save: %v", err)
	}

	rb := &recordingBatch{allBackend: allBackend{md: "Drained"}}
	// --force : le drainage doit quand même consommer le job en vol d'abord.
	_, err := runScan(context.Background(), rb, root, options{}, scanOptions{force: true}, immediatePoll)
	if err != nil {
		t.Fatalf("runScan: %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "a.md")); string(b) != "Drained\n" {
		t.Fatalf("a.md = %q, le drainage du journal aurait dû l'écrire", b)
	}
}

func TestRunScanCorruptJournalRemovedAndContinues(t *testing.T) {
	root := t.TempDir()
	pdf := filepath.Join(root, "a.pdf")
	os.WriteFile(pdf, []byte("%PDF"), 0o644)
	// Journal illisible.
	os.MkdirAll(filepath.Join(root, ".pdf2md"), 0o755)
	os.WriteFile(batch.JournalPath(root), []byte("{ pas du json"), 0o644)

	fb := allBackend{md: "Neuf"}
	sum, err := runScan(context.Background(), fb, root, options{}, scanOptions{}, immediatePoll)
	if err != nil {
		t.Fatalf("un journal corrompu ne doit pas faire échouer le scan: %v", err)
	}
	if sum.succeeded != 1 {
		t.Fatalf("résumé = %+v, attendu succeeded=1", sum)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "a.md")); string(b) != "Neuf\n" {
		t.Fatalf("a.md = %q", b)
	}
}
```

- [ ] **Step 2 : Mettre à jour `TestRunScanImplicitResumeDoesNotResubmit` (finding #2)**

Dans `cmd/pdf2md/main_test.go`, remplacer les assertions de fin de `TestRunScanImplicitResumeDoesNotResubmit` (le bloc à partir de `if sum.succeeded != 1 {`) par la sémantique sans double comptage : le fichier récupéré est compté `skipped`, pas `succeeded`.

```go
	if len(rb.submitted) != 0 {
		t.Fatalf("SubmitBatch appelé %d fois, attendu 0 (document déjà récupéré par la reprise)", len(rb.submitted))
	}
	// Pas de double comptage (finding #2) : le fichier récupéré est compté une
	// seule fois, en skipped (déjà à jour après la reprise), pas en succeeded.
	if sum.succeeded != 0 {
		t.Fatalf("succeeded = %d, attendu 0 (la reprise implicite ne se reverse pas dans le résumé)", sum.succeeded)
	}
	if sum.skipped != 1 {
		t.Fatalf("skipped = %d, attendu 1", sum.skipped)
	}
	if sum.discovered != sum.skipped+sum.submitted {
		t.Fatalf("discovered (%d) != skipped (%d) + submitted (%d)", sum.discovered, sum.skipped, sum.submitted)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "a.md")); string(b) != "Repris\n" {
		t.Fatalf("a.md = %q", b)
	}
```

- [ ] **Step 3 : Lancer les tests, vérifier l'échec**

Run: `rtk go test ./cmd/pdf2md/ -run 'TestRunResumeTolerant|TestRunScanDrains|TestRunScanCorrupt|TestRunScanImplicitResume'`
Expected: échecs (logique pas encore en place).

- [ ] **Step 4 : Ajouter `failHandle` à `scanRun`**

Dans `cmd/pdf2md/scan.go`, ajouter après `failChunk` :

```go
// failHandle compte chaque document d'un handle en échec (chemins du mapping)
// et écrit un .ocr.err.txt. Variante de failChunk pour la reprise, où l'on n'a
// que le handle (pas les Job d'origine).
func (r *scanRun) failHandle(h ocr.BatchHandle, msg string) {
	for _, path := range h.Mapping {
		writeErrorFile(path, msg)
	}
	r.mu.Lock()
	r.sum.failed += len(h.Mapping)
	r.mu.Unlock()
}
```

- [ ] **Step 5 : Réécrire `runResume` en tolérant**

Dans `cmd/pdf2md/scan.go`, remplacer entièrement la fonction `runResume` par :

```go
// runResume relit le journal des jobs en vol et les termine, de façon
// tolérante : un job réussi écrit ses .md et est retiré du journal ; un job en
// échec (poll, état non-succès, sortie indisponible, récupération) compte
// failed + .ocr.err.txt et est retiré ; une interruption préserve les jobs non
// encore traités. Séquentiel (chemin de récupération, rare).
func runResume(ctx context.Context, b ocr.BatchBackend, root string, opt options, poll pollFunc) (summary, error) {
	jr, ok, err := batch.Load(root)
	if err != nil {
		return summary{}, err
	}
	if !ok {
		return summary{}, nil
	}

	r := newScanRun(root, opt)
	r.mu.Lock()
	for _, h := range jr.Jobs {
		r.inflight[h.JobID] = h
	}
	r.mu.Unlock()

	for _, h := range jr.Jobs {
		if ctx.Err() != nil {
			r.markInterrupted()
			break
		}
		st, err := poll(ctx, b, h, 0)
		if err != nil {
			if ctx.Err() != nil {
				r.markInterrupted()
				break
			}
			r.failHandle(h, fmt.Sprintf("reprise : poll du job %s : %v", h.JobID, err))
			_ = r.doneJob(h.JobID)
			continue
		}
		if st.State != ocr.BatchSuccess {
			r.failHandle(h, fmt.Sprintf("reprise : job %s en échec (%s)", h.JobID, st.State))
			_ = r.doneJob(h.JobID)
			continue
		}
		if st.OutputFileID != "" {
			h.OutputFileID = st.OutputFileID
		}
		if h.OutputFileID == "" {
			r.failHandle(h, fmt.Sprintf("reprise : job %s sortie indisponible (OutputFileID vide)", h.JobID))
			_ = r.doneJob(h.JobID)
			continue
		}
		s, f, err := writeResults(ctx, b, h, opt)
		if err != nil {
			if ctx.Err() != nil {
				r.markInterrupted()
				break
			}
			r.failHandle(h, fmt.Sprintf("reprise : récupération du job %s : %v", h.JobID, err))
			_ = r.doneJob(h.JobID)
			continue
		}
		r.addResults(s, f)
		_ = r.doneJob(h.JobID)
	}

	if r.wasInterrupted() {
		return r.sum, ctx.Err()
	}
	return r.sum, nil
}
```

- [ ] **Step 6 : Remplacer la reprise implicite de `runScan` par un drainage indépendant de `--force`**

Dans `cmd/pdf2md/scan.go`, fonction `runScan`, remplacer le bloc actuel de reprise implicite (le `if !sopt.force { if _, ok, _ := batch.Load(root); ok { ... fold counters ... } }`) par :

```go
	// Drainage du journal en vol AVANT la classification, indépendamment de
	// --force (findings #2, #9, #12). Les compteurs de cette reprise ne sont
	// pas reversés dans le résumé : la classification qui suit compte les
	// fichiers récupérés (skipped) et re-planifie les échecs (todo).
	if jr, ok, lerr := batch.Load(root); lerr != nil {
		slog.Warn("journal inflight illisible : suppression et poursuite du scan", "err", lerr)
		_ = batch.Remove(root)
	} else if ok && len(jr.Jobs) > 0 {
		if _, derr := runResume(ctx, b, root, opt, poll); derr != nil {
			return sum, derr // interruption pendant le drainage (code 1)
		}
	}
```

(Le reste de `runScan` — classification puis `processChunks` — est déjà en place depuis Task 4.)

- [ ] **Step 7 : Lancer les nouveaux tests**

Run: `rtk go test -race ./cmd/pdf2md/ -run 'TestRunResumeTolerant|TestRunScanDrains|TestRunScanCorrupt|TestRunScanImplicitResume'`
Expected: PASS.

- [ ] **Step 8 : Lancer toute la suite avec la course**

Run: `rtk go test -race ./...`
Expected: PASS.

- [ ] **Step 9 : Vérifier le format et le vet**

Run: `rtk gofmt -l cmd/pdf2md/ && rtk go vet ./...`
Expected: aucune sortie de `gofmt`, `go vet` sans erreur.

- [ ] **Step 10 : Commit**

```bash
rtk git add cmd/pdf2md/scan.go cmd/pdf2md/scan_test.go cmd/pdf2md/main_test.go
rtk git commit -m "feat(scan) : reprise tolerante, drainage independant de --force, journal corrompu"
```

---

## Notes d'intégration des findings

- Finding #2 (double comptage) : Task 5, Step 6 (drainage qui ne reverse pas ses compteurs) + Step 2 (test mis à jour).
- Finding #5 (garde `OutputFileID` vide) : Task 4 (`processOne`) et Task 5 (`runResume`).
- Finding #9 (drainage même avec `--force`) : Task 5, Step 6 + test `TestRunScanDrainsJournalEvenWithForce`.
- Finding #12 (journal corrompu) : Task 5, Step 6 + test `TestRunScanCorruptJournalRemovedAndContinues`.

Edge accepté (spec §8) : avec `--force`, un fichier récupéré par le drainage puis re-traité par la classification est repayé une fois. Cas rare, compromis assumé pour ne pas abandonner un batch déjà payé.

## Critères d'acceptation (rappel spec §12)

1. Corpus multi-lots traité concurremment, au plus K en vol, tous les `.md` écrits → `TestProcessChunksBoundsConcurrency`.
2. Lot en échec isolé (`failed` + `.ocr.err.txt`), les autres aboutissent, code 2 → `TestProcessChunksTolerateFailedChunk` (+ `dispatch` mappe `failed>0`).
3. Interruption préserve le journal, `resume` termine sans repayer → `TestProcessChunksInterruptionPreservesJournal` + `TestRunResumeTolerant`.
4. `--batch-concurrency` borne les lots en vol, `1` reproduit le séquentiel → `TestProcessChunksBoundsConcurrency` + `TestParseScanFlagsConcurrency`.
5. Découpage et totaux déterministes → agrégation sous mutex.
6. `scan --force` draine d'abord le journal → `TestRunScanDrainsJournalEvenWithForce`.
7. PDF récupéré compté une seule fois → `TestRunScanImplicitResumeDoesNotResubmit` (mis à jour).
8. `SUCCESS` sans `OutputFileID` → `failed` sans requête malformée → `TestProcessChunksEmptyOutputGuard`.
9. `inflight.json` corrompu signalé, supprimé, scan poursuivi → `TestRunScanCorruptJournalRemovedAndContinues`.
