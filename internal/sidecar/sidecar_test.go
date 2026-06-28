package sidecar

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"pachadata.com/pdf2md/v2/internal/ocr"
)

func TestJSON(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "x.pdf")
	content := []byte("%PDF contenu connu")
	os.WriteFile(src, content, 0o644)
	wantSum := sha256.Sum256(content)
	wantHex := hex.EncodeToString(wantSum[:])

	res := ocr.Result{
		Markdown:  "p1\n\np2",
		PageCount: 2,
		Pages:     []ocr.Page{{Index: 0, Markdown: "p1"}, {Index: 1, Markdown: "p2"}},
	}
	data, err := JSON(res, "mistral-ocr-latest", src)
	if err != nil {
		t.Fatalf("JSON: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got["model"] != "mistral-ocr-latest" {
		t.Errorf("model = %v", got["model"])
	}
	if got["source_sha256"] != wantHex {
		t.Errorf("source_sha256 = %v, attendu %s", got["source_sha256"], wantHex)
	}
	if got["page_count"].(float64) != 2 {
		t.Errorf("page_count = %v", got["page_count"])
	}
	pages := got["pages"].([]any)
	if len(pages) != 2 {
		t.Fatalf("pages = %v", pages)
	}
	p0 := pages[0].(map[string]any)
	if p0["index"].(float64) != 0 || p0["markdown"] != "p1" {
		t.Errorf("pages[0] = %v", p0)
	}
}

func TestJSONNilPagesIsEmptyArray(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "x.pdf")
	os.WriteFile(src, []byte("%PDF"), 0o644)

	data, err := JSON(ocr.Result{Markdown: "x", PageCount: 1, Pages: nil}, "m", src)
	if err != nil {
		t.Fatalf("JSON: %v", err)
	}
	if !strings.Contains(string(data), "\"pages\": []") {
		t.Errorf("pages devrait être [] et non null : %s", data)
	}
}
