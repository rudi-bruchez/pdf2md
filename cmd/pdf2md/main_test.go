package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"pachadata.com/pdf2md/v2/internal/ocr"
)

type fakeBackend struct {
	md    string
	pages int
}

func (f fakeBackend) Convert(context.Context, string, ocr.Options) (ocr.Result, error) {
	return ocr.Result{Markdown: f.md, Pages: f.pages}, nil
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
