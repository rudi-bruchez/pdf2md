# pdf2md P1 batch bundling Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Wire `--max-batch-bytes` so a scan auto-splits its documents into size-bounded Mistral batches, making the default single-batch bundling robust on large corpora (big PDFs encoded as inline base64).

**Architecture:** Add a pure size estimator and a byte-aware greedy chunker to `internal/batch`, then switch `runScan` from the count-only `Chunk` to the new `ChunkBySize`, give `--max-batch-bytes` a sensible non-zero default, and drop the old `Chunk`. The orchestration stays sequential per chunk; the journal and resume are untouched (parallelism and Files-API upload remain P2).

**Tech Stack:** Go 1.26 stdlib only (`os`, `crypto/sha256`, `encoding/hex`, `path/filepath`). No third-party dependencies.

## Global Constraints

- Go 1.26.2 toolchain; module `pachadata.com/pdf2md/v2`.
- Stdlib only. No new third-party dependencies.
- Go idiomatic: errors wrapped with `fmt.Errorf("…: %w", err)` where errors occur; useful zero values; `context.Context` first parameter where present.
- Comments and user-facing strings in French, matching existing packages.
- Chunking is deterministic: same jobs in, same chunks out. Jobs arrive already sorted (from `discovery.Walk` via `batch.PlanJobs`); preserve that order.
- Size estimation must be conservative (overestimate rather than underestimate) so a chunk never aims above the real limit.
- `--max-batch-bytes <= 0` disables the byte bound; `--max-batch-items <= 0` disables the count bound; both bounds apply, the first one hit closes the chunk.
- A single document whose estimated line exceeds the byte budget is sent alone in its own chunk (a document cannot be split).
- The exact Mistral batch input-file size limit is not exposed in the fetched docs under `specs/mistral/`; the default `--max-batch-bytes` is a conservative placeholder to be pinned against the up-to-date Mistral docs at implementation. Keep the default well under the documented limit.

---

## File Structure

- `internal/batch/plan.go` — add `EstimateLineBytes` (pure) and `ChunkBySize` (byte-aware greedy chunker + `os.Stat` size lookup); remove the old `Chunk` once `runScan` no longer calls it.
- `internal/batch/plan_test.go` — add unit tests for `EstimateLineBytes` and `ChunkBySize`; remove the old `TestChunk` once `Chunk` is gone.
- `cmd/pdf2md/main.go` — switch `runScan` to `batch.ChunkBySize`; set the `--max-batch-bytes` default and update its help text and the `scanOptions.maxBytes` comment.
- `cmd/pdf2md/main_test.go` — add an integration test that a byte budget forces two batches (reusing the existing `recordingBatch` fake).

---

## Task 1: Size estimator and byte-aware chunker (additive)

**Files:**
- Modify: `internal/batch/plan.go`
- Test: `internal/batch/plan_test.go`

**Interfaces:**
- Consumes: `ocr.Job{CustomID, Path string}` (existing).
- Produces:
  - `func EstimateLineBytes(fileSize int64) int64` — estimated JSONL line size for a document of `fileSize` bytes: base64 expansion plus a fixed JSON envelope overhead.
  - `func ChunkBySize(jobs []ocr.Job, maxItems int, maxBytes int) [][]ocr.Job` — greedy chunker bounded by item count (`maxItems<=0` disables) and approximate JSONL bytes (`maxBytes<=0` disables); reads each job's file size via `os.Stat`. Returns `nil` for empty input.

This task is additive: the old `Chunk` stays (still called by `runScan`) so the build stays green. Task 2 removes it.

- [ ] **Step 1: Write the failing tests**

Add to `internal/batch/plan_test.go`. Ensure the import block includes `os`, `path/filepath`, `testing`, and the `ocr` package (the `jobsFor` helper builds `ocr.Job` values); merge with any existing imports rather than duplicating the block:

```go
import (
	"os"
	"path/filepath"
	"testing"

	"pachadata.com/pdf2md/v2/internal/ocr"
)

func TestEstimateLineBytes(t *testing.T) {
	// base64 ≈ 4*ceil(n/3) + surcoût fixe (512).
	if got := EstimateLineBytes(0); got != 512 {
		t.Errorf("EstimateLineBytes(0) = %d, attendu 512", got)
	}
	if got := EstimateLineBytes(3); got != 516 {
		t.Errorf("EstimateLineBytes(3) = %d, attendu 516", got)
	}
	if got := EstimateLineBytes(1000); got != 1848 {
		t.Errorf("EstimateLineBytes(1000) = %d, attendu 1848", got)
	}
}

// writeSized crée un fichier de n octets et renvoie son chemin.
func writeSized(t *testing.T, dir, name string, n int) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, make([]byte, n), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	return p
}

func jobsFor(paths ...string) []ocr.Job {
	jobs := make([]ocr.Job, 0, len(paths))
	for _, p := range paths {
		jobs = append(jobs, ocr.Job{CustomID: "doc::" + filepath.Base(p), Path: p})
	}
	return jobs
}

func TestChunkBySizeByteSplit(t *testing.T) {
	dir := t.TempDir()
	a := writeSized(t, dir, "a.pdf", 1000) // ligne estimée 1848
	b := writeSized(t, dir, "b.pdf", 1000)
	// budget 2500 : a seul tient (1848), a+b dépasse (3696) -> 2 lots.
	got := ChunkBySize(jobsFor(a, b), 0, 2500)
	if len(got) != 2 || len(got[0]) != 1 || len(got[1]) != 1 {
		t.Fatalf("découpage = %v", got)
	}
}

func TestChunkBySizeNoByteBound(t *testing.T) {
	dir := t.TempDir()
	a := writeSized(t, dir, "a.pdf", 1000)
	b := writeSized(t, dir, "b.pdf", 1000)
	got := ChunkBySize(jobsFor(a, b), 0, 0) // borne taille désactivée
	if len(got) != 1 || len(got[0]) != 2 {
		t.Fatalf("découpage = %v", got)
	}
}

func TestChunkBySizeItemBound(t *testing.T) {
	dir := t.TempDir()
	a := writeSized(t, dir, "a.pdf", 30)
	b := writeSized(t, dir, "b.pdf", 30)
	c := writeSized(t, dir, "c.pdf", 30)
	got := ChunkBySize(jobsFor(a, b, c), 2, 0) // borne nombre = 2
	if len(got) != 2 || len(got[0]) != 2 || len(got[1]) != 1 {
		t.Fatalf("découpage = %v", got)
	}
}

func TestChunkBySizeOversizedDocAlone(t *testing.T) {
	dir := t.TempDir()
	a := writeSized(t, dir, "a.pdf", 1000) // estimé 1848 > budget 1000
	got := ChunkBySize(jobsFor(a), 0, 1000)
	if len(got) != 1 || len(got[0]) != 1 {
		t.Fatalf("un document seul surdimensionné doit former son propre lot : %v", got)
	}
}

func TestChunkBySizeEmpty(t *testing.T) {
	if got := ChunkBySize(nil, 0, 0); got != nil {
		t.Fatalf("entrée vide devrait donner nil, eu %v", got)
	}
}
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/batch/ -run "EstimateLineBytes|ChunkBySize"`
Expected: FAIL (build error: `undefined: EstimateLineBytes`, `undefined: ChunkBySize`).

- [ ] **Step 3: Write the implementation**

Add to `internal/batch/plan.go`. Add `"os"` to the import block, and append these definitions:

```go
// jsonlOverheadBytes majore l'enveloppe JSON d'une ligne batch (custom_id, body,
// préfixe data-URI, modèle, table_format). Conservateur.
const jsonlOverheadBytes = 512

// EstimateLineBytes estime la taille de la ligne JSONL d'un document à partir de
// la taille du fichier : base64 (~4/3) plus un surcoût d'enveloppe fixe.
func EstimateLineBytes(fileSize int64) int64 {
	base64Len := 4 * ((fileSize + 2) / 3) // 4*ceil(n/3)
	return base64Len + jsonlOverheadBytes
}

// ChunkBySize découpe les jobs en lots bornés par le nombre (maxItems, <=0 = pas
// de borne) et par la taille approximative du JSONL (maxBytes, <=0 = pas de
// borne). Un document seul dont la ligne dépasse maxBytes forme son propre lot.
// L'ordre des jobs est préservé ; à entrée identique, découpage identique.
func ChunkBySize(jobs []ocr.Job, maxItems int, maxBytes int) [][]ocr.Job {
	if len(jobs) == 0 {
		return nil
	}
	var chunks [][]ocr.Job
	var cur []ocr.Job
	var curBytes int64
	for _, j := range jobs {
		line := EstimateLineBytes(fileSize(j.Path))
		overItems := maxItems > 0 && len(cur)+1 > maxItems
		overBytes := maxBytes > 0 && curBytes+line > int64(maxBytes)
		if len(cur) > 0 && (overItems || overBytes) {
			chunks = append(chunks, cur)
			cur = nil
			curBytes = 0
		}
		cur = append(cur, j)
		curBytes += line
	}
	if len(cur) > 0 {
		chunks = append(chunks, cur)
	}
	return chunks
}

// fileSize renvoie la taille du fichier, ou 0 s'il est illisible : dans ce cas le
// document sera de toute façon mis en échec à la soumission (lecture du PDF).
func fileSize(path string) int64 {
	info, err := os.Stat(path)
	if err != nil {
		return 0
	}
	return info.Size()
}
```

- [ ] **Step 4: Run tests to verify they pass**

Run: `go test ./internal/batch/` then `go vet ./internal/batch/` and `go build ./...`
Expected: PASS, vet clean, build clean (old `Chunk` still present and used by `runScan`).

- [ ] **Step 5: Commit**

```bash
git add internal/batch/plan.go internal/batch/plan_test.go
git commit -m "internal/batch : estimation de taille + découpage byte-aware (ChunkBySize)"
```

---

## Task 2: Wire ChunkBySize into the scan, set the default, drop Chunk

**Files:**
- Modify: `cmd/pdf2md/main.go`
- Modify: `cmd/pdf2md/main_test.go`
- Modify: `internal/batch/plan.go` (remove old `Chunk`)
- Modify: `internal/batch/plan_test.go` (remove old `TestChunk`)

**Interfaces:**
- Consumes: `batch.ChunkBySize(jobs []ocr.Job, maxItems int, maxBytes int) [][]ocr.Job` (Task 1); the existing `recordingBatch` fake in `main_test.go` (embeds `allBackend`, records `submitted [][]ocr.Job`); `immediatePoll`; `scanOptions{maxItems, maxBytes int, ...}`.
- Produces: no new exported symbols; `runScan` now chunks by size, and `--max-batch-bytes` has a non-zero default.

- [ ] **Step 1: Write the failing integration test**

Add to `cmd/pdf2md/main_test.go`:

```go
func TestRunScanSplitsByBytes(t *testing.T) {
	root := t.TempDir()
	a := filepath.Join(root, "a.pdf")
	b := filepath.Join(root, "b.pdf")
	os.WriteFile(a, make([]byte, 1000), 0o644) // ligne estimée 1848 chacun
	os.WriteFile(b, make([]byte, 1000), 0o644)

	rb := &recordingBatch{allBackend: allBackend{md: "X"}}
	// budget 2500 : a seul tient, a+b dépasse -> 2 lots -> 2 SubmitBatch.
	sum, err := runScan(context.Background(), rb, root, options{}, scanOptions{maxBytes: 2500}, immediatePoll)
	if err != nil {
		t.Fatalf("runScan: %v", err)
	}
	if len(rb.submitted) != 2 {
		t.Fatalf("SubmitBatch appelé %d fois, attendu 2 (deux lots bornés par taille)", len(rb.submitted))
	}
	if sum.succeeded != 2 {
		t.Fatalf("résumé = %+v", sum)
	}
	for _, p := range []string{a, b} {
		md := p[:len(p)-len(".pdf")] + ".md"
		if c, _ := os.ReadFile(md); string(c) != "X\n" {
			t.Fatalf("%s = %q", md, c)
		}
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./cmd/pdf2md/ -run RunScanSplitsByBytes`
Expected: FAIL — `runScan` still calls `batch.Chunk` (count-only), so the byte budget is ignored and only 1 batch is submitted (`len(rb.submitted) == 1`).

- [ ] **Step 3: Switch `runScan` to `ChunkBySize`**

In `cmd/pdf2md/main.go`, find the chunk loop in `runScan`:

```go
	for _, chunk := range batch.Chunk(jobs, sopt.maxItems) {
```

Replace it with:

```go
	for _, chunk := range batch.ChunkBySize(jobs, sopt.maxItems, sopt.maxBytes) {
```

- [ ] **Step 4: Run the test to verify it passes**

Run: `go test ./cmd/pdf2md/ -run RunScanSplitsByBytes`
Expected: PASS (two chunks → two `SubmitBatch` calls, both `.md` written).

- [ ] **Step 5: Set the `--max-batch-bytes` default and update the comment**

In `cmd/pdf2md/main.go`, the flag registration currently reads:

```go
		fs.IntVar(&sopt.maxBytes, "max-batch-bytes", 0, "taille max approximative du JSONL (non appliqué en P0)")
```

Replace it with a conservative non-zero default and corrected help text:

```go
		fs.IntVar(&sopt.maxBytes, "max-batch-bytes", 100_000_000, "taille max approximative du JSONL d'un lot, en octets (0 = illimité)")
```

In the `scanOptions` struct, update the field comment:

```go
	maxBytes       int // borne de taille approximative du JSONL d'un lot (octets) ; 0 = illimité
```

Note: this default applies only on the CLI path (`parseScanFlags`); tests that call `runScan` with `scanOptions{}` keep `maxBytes == 0` (byte bound disabled) and are unaffected. The exact value is a placeholder to pin against the Mistral batch input-file size limit at implementation; keep it well under that limit.

- [ ] **Step 6: Remove the now-unused `Chunk` and its test**

In `internal/batch/plan.go`, delete the entire `Chunk` function (the `func Chunk(jobs []ocr.Job, maxItems int) [][]ocr.Job { ... }` block and its doc comment).

In `internal/batch/plan_test.go`, delete `TestChunk` entirely.

- [ ] **Step 7: Run the whole suite and static checks**

Run: `go test ./... && go vet ./... && go build ./...`
Expected: all PASS, vet clean, build clean. No unused-function or unused-import warnings (the old `Chunk` is gone; `batch.ChunkBySize` is used by `runScan`).

- [ ] **Step 8: Commit**

```bash
git add cmd/pdf2md/main.go cmd/pdf2md/main_test.go internal/batch/plan.go internal/batch/plan_test.go
git commit -m "cmd/pdf2md : scan découpé par taille de JSONL, défaut --max-batch-bytes, retrait de Chunk"
```

---

## Final verification

- [ ] Run the whole suite: `go test ./... && go vet ./... && go build ./...`. Expected: all PASS.
- [ ] Confirm no third-party dependency crept in: `go list -m all` shows only the module itself and the toolchain.
- [ ] Build the binary and confirm the flag default surfaces in usage: `go build -o /tmp/pdf2md ./cmd/pdf2md && /tmp/pdf2md scan -h 2>&1 | grep max-batch-bytes`. Expected: the help line shows `max-batch-bytes` with the new default `100000000`; then `rm -f /tmp/pdf2md`.
- [ ] Spot-check determinism: `ChunkBySize` over the same jobs yields the same chunk boundaries (covered by the unit tests; no extra run needed).
