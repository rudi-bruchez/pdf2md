package batch

import (
	"os"
	"path/filepath"
	"testing"

	"pachadata.com/pdf2md/v2/internal/ocr"
)

func TestCustomIDStableAndPathSensitive(t *testing.T) {
	a := CustomID("/root", "/root/sub/x.pdf")
	again := CustomID("/root", "/root/sub/x.pdf")
	b := CustomID("/root", "/root/sub/y.pdf")
	if a != again {
		t.Fatal("custom_id non déterministe")
	}
	if a == b {
		t.Fatal("deux chemins distincts partagent un custom_id")
	}
	if len(a) < 8 || a[:5] != "doc::" {
		t.Fatalf("format inattendu : %q", a)
	}
}

func TestPlanJobsPreservesOrder(t *testing.T) {
	jobs := PlanJobs("/root", []string{"/root/b.pdf", "/root/a.pdf"})
	if len(jobs) != 2 || jobs[0].Path != "/root/b.pdf" {
		t.Fatalf("ordre = %+v", jobs)
	}
}

func TestChunk(t *testing.T) {
	jobs := PlanJobs("/root", []string{"/root/1.pdf", "/root/2.pdf", "/root/3.pdf"})
	chunks := Chunk(jobs, 2)
	if len(chunks) != 2 || len(chunks[0]) != 2 || len(chunks[1]) != 1 {
		t.Fatalf("chunks = %v", chunks)
	}
	if one := Chunk(jobs, 0); len(one) != 1 || len(one[0]) != 3 {
		t.Fatalf("maxItems=0 devrait donner un seul lot : %v", one)
	}
}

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
