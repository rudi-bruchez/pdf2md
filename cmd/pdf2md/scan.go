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

// runResume relit le journal des jobs en vol, les termine, écrit les .md
// manquants, puis supprime le journal.
func runResume(ctx context.Context, b ocr.BatchBackend, root string, opt options, poll pollFunc) (summary, error) {
	var sum summary
	jr, ok, err := batch.Load(root)
	if err != nil {
		return sum, err
	}
	if !ok {
		return sum, nil // rien à reprendre
	}
	for _, h := range jr.Jobs {
		st, err := poll(ctx, b, h, 0)
		if err != nil {
			return sum, err
		}
		if st.State != ocr.BatchSuccess {
			_ = batch.Remove(root) // ne pas laisser un journal orphelin bloquer les runs futurs
			return sum, fmt.Errorf("reprise : job %s en échec (%s)", h.JobID, st.State)
		}
		if st.OutputFileID != "" {
			h.OutputFileID = st.OutputFileID
		}
		s, f, err := writeResults(ctx, b, h, opt)
		if err != nil {
			return sum, err
		}
		sum.succeeded += s
		sum.failed += f
	}
	if err := batch.Remove(root); err != nil {
		return sum, err
	}
	return sum, nil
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

	// Reprise implicite avant la classification : les .md récupérés par la
	// reprise seront vus comme "à jour" et skippés à l'étape suivante.
	if !sopt.force {
		if _, ok, _ := batch.Load(root); ok {
			rs, err := runResume(ctx, b, root, opt, poll)
			if err != nil {
				return sum, err
			}
			sum.succeeded += rs.succeeded
			sum.failed += rs.failed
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
	for _, chunk := range batch.ChunkBySize(jobs, sopt.maxItems, sopt.maxBytes) {
		h, err := b.SubmitBatch(ctx, chunk, ocrOptions(opt))
		if err != nil {
			return sum, err
		}
		sum.submitted += len(chunk)

		jr := batch.Journal{ToolVersion: version, Model: opt.model, BaseURL: opt.baseURL, Jobs: []ocr.BatchHandle{h}}
		if err := batch.Save(root, jr); err != nil {
			return sum, err
		}

		st, err := poll(ctx, b, h, sopt.pollInterval)
		if err != nil {
			return sum, err
		}
		if st.State != ocr.BatchSuccess {
			return sum, fmt.Errorf("job batch %s en échec (%s)", h.JobID, st.State)
		}
		h.OutputFileID = st.OutputFileID

		s, f, err := writeResults(ctx, b, h, opt)
		if err != nil {
			return sum, err
		}
		sum.succeeded += s
		sum.failed += f

		if err := batch.Remove(root); err != nil {
			return sum, err
		}
	}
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
