package atomic

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWriteFileCreatesAndOverwrites(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "out.md")

	if err := WriteFile(p, []byte("un"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if b, _ := os.ReadFile(p); string(b) != "un" {
		t.Fatalf("contenu = %q, attendu %q", b, "un")
	}

	if err := WriteFile(p, []byte("deux"), 0o644); err != nil {
		t.Fatalf("WriteFile overwrite: %v", err)
	}
	if b, _ := os.ReadFile(p); string(b) != "deux" {
		t.Fatalf("contenu = %q, attendu %q", b, "deux")
	}

	// Aucun fichier temporaire ne doit subsister.
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("%d entrées restantes, attendu 1", len(entries))
	}
}
