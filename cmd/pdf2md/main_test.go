package main

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"pachadata.com/pdf2md/v2/internal/batch"
	"pachadata.com/pdf2md/v2/internal/ocr"
)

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

type fakeBackend struct {
	md    string
	pages int
}

func (f fakeBackend) Convert(context.Context, string, ocr.Options) (ocr.Result, error) {
	return ocr.Result{Markdown: f.md, PageCount: f.pages}, nil
}

func TestRunFileWritesSiblingMarkdown(t *testing.T) {
	dir := t.TempDir()
	pdf := filepath.Join(dir, "doc.pdf")
	os.WriteFile(pdf, []byte("%PDF"), 0o644)

	err := runFile(context.Background(), fakeBackend{md: "a-\nb", pages: 1}, pdf, options{})
	if err != nil {
		t.Fatalf("runFile: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(dir, "doc.md"))
	if err != nil {
		t.Fatalf("lecture .md : %v", err)
	}
	// clean.Render dé-césure "a-\nb" -> "ab\n"
	if string(got) != "ab\n" {
		t.Fatalf("md = %q", got)
	}
}

func immediatePoll(ctx context.Context, b ocr.BatchBackend, h ocr.BatchHandle, _ time.Duration) (ocr.BatchStatus, error) {
	return b.PollBatch(ctx, h)
}

func TestRunScanWritesMarkdownAndSkips(t *testing.T) {
	root := t.TempDir()
	pdfA := filepath.Join(root, "a.pdf")
	pdfB := filepath.Join(root, "sub", "b.pdf")
	os.MkdirAll(filepath.Dir(pdfB), 0o755)
	os.WriteFile(pdfA, []byte("%PDF a"), 0o644)
	os.WriteFile(pdfB, []byte("%PDF b"), 0o644)

	// allBackend renvoie le même markdown pour chaque document, quel que soit
	// le custom_id calculé par runScan : le test n'a pas à les deviner.
	fb := allBackend{md: "Bonjour"}

	sum, err := runScan(context.Background(), fb, root, options{}, scanOptions{}, immediatePoll)
	if err != nil {
		t.Fatalf("runScan: %v", err)
	}
	if sum.discovered != 2 || sum.succeeded != 2 || sum.failed != 0 {
		t.Fatalf("résumé = %+v", sum)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "a.md")); string(b) != "Bonjour\n" {
		t.Fatalf("a.md = %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "sub", "b.md")); string(b) != "Bonjour\n" {
		t.Fatalf("b.md = %q", b)
	}

	// Le journal doit avoir été supprimé.
	if _, err := os.Stat(filepath.Join(root, ".pdf2md", "inflight.json")); !os.IsNotExist(err) {
		t.Fatal("le journal aurait dû être supprimé")
	}

	// Second run : tout est à jour, rien n'est soumis.
	sum2, err := runScan(context.Background(), fb, root, options{}, scanOptions{}, immediatePoll)
	if err != nil {
		t.Fatalf("runScan 2: %v", err)
	}
	if sum2.submitted != 0 || sum2.skipped != 2 {
		t.Fatalf("résumé 2 = %+v", sum2)
	}
}

func TestRunResumeConsumesJournal(t *testing.T) {
	root := t.TempDir()
	pdf := filepath.Join(root, "a.pdf")
	os.WriteFile(pdf, []byte("%PDF"), 0o644)

	cid := batch.CustomID(root, pdf)
	jr := batch.Journal{
		ToolVersion: version,
		Jobs: []ocr.BatchHandle{{
			JobID: "job", InputFileID: "in", OutputFileID: "out",
			Mapping: map[string]string{cid: pdf},
		}},
	}
	if err := batch.Save(root, jr); err != nil {
		t.Fatalf("Save: %v", err)
	}

	fb := allBackend{md: "Repris"}
	sum, err := runResume(context.Background(), fb, root, options{}, immediatePoll)
	if err != nil {
		t.Fatalf("runResume: %v", err)
	}
	if sum.succeeded != 1 {
		t.Fatalf("résumé = %+v", sum)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "a.md")); string(b) != "Repris\n" {
		t.Fatalf("a.md = %q", b)
	}
	if _, err := os.Stat(batch.JournalPath(root)); !os.IsNotExist(err) {
		t.Fatal("journal non supprimé après reprise")
	}
}

// TestRunScanDryRunNeedsNoBackend vérifie que le dry-run ne panique pas avec
// un backend nil et ne produit aucun fichier .md.
func TestRunScanDryRunNeedsNoBackend(t *testing.T) {
	root := t.TempDir()
	pdf := filepath.Join(root, "a.pdf")
	if err := os.WriteFile(pdf, []byte("%PDF"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	sum, err := runScan(context.Background(), nil, root, options{}, scanOptions{dryRun: true}, immediatePoll)
	if err != nil {
		t.Fatalf("runScan dry-run: %v", err)
	}
	if sum.discovered != 1 {
		t.Fatalf("discovered = %d, attendu 1", sum.discovered)
	}
	if sum.submitted != 0 {
		t.Fatalf("submitted = %d, attendu 0", sum.submitted)
	}
	// Aucun .md ne doit avoir été écrit.
	if _, err := os.Stat(filepath.Join(root, "a.md")); !os.IsNotExist(err) {
		t.Fatal("a.md ne devrait pas exister en dry-run")
	}
}

// allBackend implémente ocr.BatchBackend et renvoie le même markdown pour
// chaque document, quel que soit le custom_id.
type allBackend struct{ md string }

func (allBackend) Convert(context.Context, string, ocr.Options) (ocr.Result, error) {
	return ocr.Result{}, nil
}
func (allBackend) SubmitBatch(_ context.Context, jobs []ocr.Job, _ ocr.Options) (ocr.BatchHandle, error) {
	mapping := map[string]string{}
	for _, j := range jobs {
		mapping[j.CustomID] = j.Path
	}
	return ocr.BatchHandle{JobID: "job", InputFileID: "in", OutputFileID: "out", Mapping: mapping}, nil
}
func (allBackend) PollBatch(context.Context, ocr.BatchHandle) (ocr.BatchStatus, error) {
	return ocr.BatchStatus{State: ocr.BatchSuccess, OutputFileID: "out"}, nil
}
func (a allBackend) FetchResults(_ context.Context, h ocr.BatchHandle) ([]ocr.BatchResult, error) {
	var out []ocr.BatchResult
	for id := range h.Mapping {
		out = append(out, ocr.BatchResult{CustomID: id, Result: ocr.Result{Markdown: a.md, PageCount: 1}})
	}
	return out, nil
}

// recordingBatch enregistre les appels SubmitBatch pour vérifier qu'une reprise
// implicite ne resoumet pas les documents déjà récupérés.
type recordingBatch struct {
	allBackend
	submitted [][]ocr.Job
}

func (r *recordingBatch) SubmitBatch(ctx context.Context, jobs []ocr.Job, opt ocr.Options) (ocr.BatchHandle, error) {
	r.submitted = append(r.submitted, jobs)
	return r.allBackend.SubmitBatch(ctx, jobs, opt)
}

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

func TestRunScanImplicitResumeDoesNotResubmit(t *testing.T) {
	root := t.TempDir()
	pdf := filepath.Join(root, "a.pdf")
	os.WriteFile(pdf, []byte("%PDF"), 0o644)

	cid := batch.CustomID(root, pdf)
	jr := batch.Journal{
		ToolVersion: version,
		Jobs: []ocr.BatchHandle{{
			JobID: "job", InputFileID: "in", OutputFileID: "out",
			Mapping: map[string]string{cid: pdf},
		}},
	}
	if err := batch.Save(root, jr); err != nil {
		t.Fatalf("Save: %v", err)
	}

	rb := &recordingBatch{allBackend: allBackend{md: "Repris"}}
	sum, err := runScan(context.Background(), rb, root, options{}, scanOptions{}, immediatePoll)
	if err != nil {
		t.Fatalf("runScan: %v", err)
	}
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
}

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

func TestPagesToZeroBased(t *testing.T) {
	ok := map[string]string{
		"1-10":    "0-9",
		"3":       "2",
		"5-":      "4-",
		"-10":     "-9",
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
