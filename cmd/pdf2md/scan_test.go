package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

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

	// a.pdf existe sur disque : la découverte le trouve et --force le resoumet.
	pdf := filepath.Join(root, "a.pdf")
	os.WriteFile(pdf, []byte("%PDF"), 0o644)

	// drained.pdf est un fichier fantôme : il n'existe PAS sur disque.
	// La découverte ne le trouve jamais ; --force ne le resoumet donc jamais.
	// La seule façon que drained.md soit écrit est que le drainage du journal
	// ait lieu avant la classification (finding #9). Si le drainage est sauté,
	// l'assertion ci-dessous échoue, prouvant la régression.
	drained := filepath.Join(root, "drained.pdf")
	cid := batch.CustomID(root, drained)
	jr := batch.Journal{
		ToolVersion: version,
		Jobs: []ocr.BatchHandle{{
			JobID: "job", OutputFileID: "out",
			Mapping: map[string]string{cid: drained},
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
	// drained.md ne peut exister que par le drainage : drained.pdf est absent du
	// disque, donc jamais découvert ni resoumis par --force.
	if b, _ := os.ReadFile(filepath.Join(root, "drained.md")); string(b) != "Drained\n" {
		t.Fatalf("drained.md = %q, le drainage du journal aurait dû l'écrire", b)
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

// uniqueJobBatch attribue un JobID unique par lot, pour exercer le journal
// multi-jobs avec plusieurs handles distincts en vol simultanément.
type uniqueJobBatch struct {
	allBackend
	counter int32
}

func (u *uniqueJobBatch) SubmitBatch(ctx context.Context, jobs []ocr.Job, opt ocr.Options) (ocr.BatchHandle, error) {
	h, _ := u.allBackend.SubmitBatch(ctx, jobs, opt)
	h.JobID = fmt.Sprintf("job-%d", atomic.AddInt32(&u.counter, 1))
	return h, nil
}

func TestProcessChunksInterruptionPreservesMultipleJobs(t *testing.T) {
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "a.pdf"), []byte("%PDF"), 0o644)
	os.WriteFile(filepath.Join(root, "b.pdf"), []byte("%PDF"), 0o644)

	ctx, cancel := context.WithCancel(context.Background())

	// Barrière : on n'annule qu'une fois les DEUX lots soumis (addJob fait
	// avant poll), de sorte que les deux handles sont dans le journal au
	// moment de l'annulation. Rendez-vous déterministe, sans sleep.
	var pmu sync.Mutex
	arrived := 0
	ready := make(chan struct{})
	poll := func(pctx context.Context, b ocr.BatchBackend, h ocr.BatchHandle, _ time.Duration) (ocr.BatchStatus, error) {
		pmu.Lock()
		arrived++
		n := arrived
		pmu.Unlock()
		if n == 2 {
			cancel()
			close(ready)
		}
		<-ready
		return ocr.BatchStatus{}, pctx.Err()
	}

	fb := &uniqueJobBatch{allBackend: allBackend{md: "X"}}
	// maxItems 1 => un lot par PDF ; concurrency 2 => les deux en vol ensemble.
	_, err := runScan(ctx, fb, root, options{}, scanOptions{maxItems: 1, concurrency: 2}, poll)
	if err == nil {
		t.Fatal("une interruption doit renvoyer une erreur")
	}
	jr, ok, lerr := batch.Load(root)
	if lerr != nil || !ok {
		t.Fatalf("journal des jobs en vol non préservé: ok=%v err=%v", ok, lerr)
	}
	if len(jr.Jobs) != 2 {
		t.Fatalf("journal contient %d jobs, attendu 2 (deux handles distincts en vol)", len(jr.Jobs))
	}
}
