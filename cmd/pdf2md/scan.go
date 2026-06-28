// Orchestration du mode scan/resume : découverte, classification, soumission par
// lots, polling, écriture des .md voisins, et journal transitoire des jobs en vol.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"pachadata.com/pdf2md/v2/internal/atomic"
	"pachadata.com/pdf2md/v2/internal/batch"
	"pachadata.com/pdf2md/v2/internal/clean"
	"pachadata.com/pdf2md/v2/internal/discovery"
	"pachadata.com/pdf2md/v2/internal/ocr"
)

// errInterrompu est la sentinelle renvoyée quand le drapeau interrupted est
// levé hors d'un contexte annulé (filet de sécurité, évite un exit code 0
// silencieux si markInterrupted est appelé sur un chemin non-ctx futur).
var errInterrompu = errors.New("traitement interrompu")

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

type summary struct {
	discovered, skipped, submitted, succeeded, failed int
}

type pollFunc func(ctx context.Context, b ocr.BatchBackend, h ocr.BatchHandle, interval time.Duration) (ocr.BatchStatus, error)

// pollUntilDone interroge le job jusqu'à un état terminal, avec un intervalle.
func pollUntilDone(ctx context.Context, b ocr.BatchBackend, h ocr.BatchHandle, interval time.Duration) (ocr.BatchStatus, error) {
	if interval <= 0 {
		interval = 10 * time.Second
	}
	for {
		st, err := b.PollBatch(ctx, h)
		if err != nil {
			return ocr.BatchStatus{}, err
		}
		if st.State != ocr.BatchRunning {
			return st, nil
		}
		select {
		case <-ctx.Done():
			return ocr.BatchStatus{}, ctx.Err()
		case <-time.After(interval):
		}
	}
}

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
		if err := ctx.Err(); err != nil {
			return r.sum, err
		}
		return r.sum, errInterrompu
	}
	return r.sum, nil
}

// runScan découvre, classe, soumet par lots, poll, récupère, écrit les .md.
// En mode dry-run, la fonction retourne après le comptage sans jamais utiliser
// le backend b (qui peut être nil dans ce cas). La reprise implicite a lieu
// avant la classification pour que les .md récupérés ne soient pas resoumis.
func runScan(ctx context.Context, b ocr.BatchBackend, root string, opt options, sopt scanOptions, poll pollFunc) (summary, error) {
	var sum summary

	pdfs, err := discovery.Walk(root, discovery.Options{
		ExcludeGlobs:   sopt.excludeGlobs,
		IncludeHidden:  sopt.includeHidden,
		FollowSymlinks: sopt.followSymlinks,
	})
	if err != nil {
		return sum, err
	}
	sum.discovered = len(pdfs)

	// Le dry-run s'arrête ici : on ne touche jamais au backend.
	if sopt.dryRun {
		for _, p := range pdfs {
			if sopt.force {
				continue
			}
			need, err := discovery.NeedsProcessing(p)
			if err != nil {
				return sum, err
			}
			if !need {
				sum.skipped++
			}
		}
		return sum, nil
	}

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

	// Classification après la reprise : les fichiers déjà écrits sont skippés.
	var todo []string
	for _, p := range pdfs {
		if sopt.force {
			todo = append(todo, p)
			continue
		}
		need, err := discovery.NeedsProcessing(p)
		if err != nil {
			return sum, err
		}
		if need {
			todo = append(todo, p)
		} else {
			sum.skipped++
		}
	}

	if len(todo) == 0 {
		return sum, nil
	}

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

// writeResults récupère les résultats d'un lot et écrit les .md voisins.
func writeResults(ctx context.Context, b ocr.BatchBackend, h ocr.BatchHandle, opt options) (succeeded, failed int, err error) {
	results, err := b.FetchResults(ctx, h)
	if err != nil {
		return 0, 0, err
	}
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
		if strings.TrimSpace(md) == "" {
			writeErrorFile(path, "résultat OCR vide")
			failed++
			continue
		}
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
	return succeeded, failed, nil
}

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

// failChunk compte chaque document d'un lot en échec et écrit un .ocr.err.txt.
func (r *scanRun) failChunk(chunk []ocr.Job, msg string) {
	for _, jb := range chunk {
		writeErrorFile(jb.Path, msg)
	}
	r.mu.Lock()
	r.sum.failed += len(chunk)
	r.mu.Unlock()
}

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
		if err := ctx.Err(); err != nil {
			return r.sum, err
		}
		return r.sum, errInterrompu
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
