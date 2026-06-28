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
