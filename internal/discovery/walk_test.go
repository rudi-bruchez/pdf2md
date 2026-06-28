package discovery

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestWalkFindsPDFsRecursivelySorted(t *testing.T) {
	root := t.TempDir()
	mk := func(rel string) {
		p := filepath.Join(root, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte("x"), 0o644)
	}
	mk("b.pdf")
	mk("sub/a.PDF")
	mk("notes.txt")
	mk(".hidden/h.pdf")

	got, err := Walk(root, Options{})
	if err != nil {
		t.Fatalf("Walk: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("got %v", got)
	}
	if filepath.Base(got[0]) != "b.pdf" || filepath.Base(got[1]) != "a.PDF" {
		// trié par chemin : root/b.pdf avant root/sub/a.PDF
		t.Fatalf("ordre inattendu : %v", got)
	}
}

func TestWalkExcludeGlob(t *testing.T) {
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "keep.pdf"), []byte("x"), 0o644)
	os.MkdirAll(filepath.Join(root, "skip"), 0o755)
	os.WriteFile(filepath.Join(root, "skip", "drop.pdf"), []byte("x"), 0o644)

	got, err := Walk(root, Options{ExcludeGlobs: []string{"skip/*"}})
	if err != nil {
		t.Fatalf("Walk: %v", err)
	}
	if len(got) != 1 || filepath.Base(got[0]) != "keep.pdf" {
		t.Fatalf("got %v", got)
	}
}

func TestNeedsProcessing(t *testing.T) {
	dir := t.TempDir()
	pdf := filepath.Join(dir, "x.pdf")
	md := filepath.Join(dir, "x.md")
	os.WriteFile(pdf, []byte("x"), 0o644)

	// Pas de .md : à traiter.
	if ok, _ := NeedsProcessing(pdf); !ok {
		t.Fatal("sans .md devrait être à traiter")
	}

	// .md récent et non vide : sauté.
	os.WriteFile(md, []byte("contenu"), 0o644)
	future := time.Now().Add(time.Hour)
	os.Chtimes(md, future, future)
	if ok, _ := NeedsProcessing(pdf); ok {
		t.Fatal(".md récent et non vide ne devrait pas être à traiter")
	}

	// .md vide : à traiter.
	os.WriteFile(md, []byte(""), 0o644)
	os.Chtimes(md, future, future)
	if ok, _ := NeedsProcessing(pdf); !ok {
		t.Fatal(".md vide devrait être à traiter")
	}

	// .md plus ancien que le PDF : à traiter.
	os.WriteFile(md, []byte("contenu"), 0o644)
	past := time.Now().Add(-time.Hour)
	os.Chtimes(md, past, past)
	now := time.Now()
	os.Chtimes(pdf, now, now)
	if ok, _ := NeedsProcessing(pdf); !ok {
		t.Fatal(".md plus ancien devrait être à traiter")
	}
}

func TestWalkSkipsSymlinkByDefault(t *testing.T) {
	root := t.TempDir()
	real := filepath.Join(root, "a.pdf")
	os.WriteFile(real, []byte("x"), 0o644)
	link := filepath.Join(root, "link.pdf")
	if err := os.Symlink(real, link); err != nil {
		t.Skip("lien symbolique non supporté sur cette plateforme :", err)
	}

	// Par défaut les symlinks sont ignorés : un seul PDF trouvé.
	got, err := Walk(root, Options{})
	if err != nil {
		t.Fatalf("Walk: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("attendu 1 fichier (symlink ignoré), obtenu %d : %v", len(got), got)
	}
	if got[0] != real {
		t.Fatalf("attendu %s, obtenu %s", real, got[0])
	}
}

func TestWalkRejectsBadGlob(t *testing.T) {
	_, err := Walk(t.TempDir(), Options{ExcludeGlobs: []string{"[draft"}})
	if err == nil {
		t.Fatal("un motif invalide doit renvoyer une erreur")
	}
	if !errors.Is(err, filepath.ErrBadPattern) {
		t.Fatalf("err = %v, attendu ErrBadPattern", err)
	}
}

func TestStripExtPaths(t *testing.T) {
	if got := MarkdownPath("/x/y.pdf"); got != "/x/y.md" {
		t.Fatalf("MarkdownPath = %q", got)
	}
	if got := SidecarPath("/x/y.pdf"); got != "/x/y.ocr.json" {
		t.Fatalf("SidecarPath = %q", got)
	}
	if got := ErrorPath("/x/y.pdf"); got != "/x/y.ocr.err.txt" {
		t.Fatalf("ErrorPath = %q", got)
	}
	if got := MarkdownPath("/x/noext"); got != "/x/noext.md" {
		t.Fatalf("MarkdownPath sans extension = %q", got)
	}
}
