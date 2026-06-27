package batch

import "testing"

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
