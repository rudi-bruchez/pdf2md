package batch

import (
	"path/filepath"
	"testing"

	"pachadata.com/pdf2md/v2/internal/ocr"
)

func TestJournalRoundTrip(t *testing.T) {
	root := t.TempDir()

	if _, ok, err := Load(root); err != nil || ok {
		t.Fatalf("Load vide : ok=%v err=%v", ok, err)
	}

	j := Journal{
		ToolVersion: "0.1.0",
		Model:       "mistral-ocr-latest",
		Jobs: []ocr.BatchHandle{{
			JobID:       "job-1",
			InputFileID: "file-in",
			Mapping:     map[string]string{"doc::a": filepath.Join(root, "a.pdf")},
		}},
	}
	if err := Save(root, j); err != nil {
		t.Fatalf("Save: %v", err)
	}

	got, ok, err := Load(root)
	if err != nil || !ok {
		t.Fatalf("Load: ok=%v err=%v", ok, err)
	}
	if len(got.Jobs) != 1 || got.Jobs[0].JobID != "job-1" {
		t.Fatalf("journal relu = %+v", got)
	}
	if got.Jobs[0].Mapping["doc::a"] == "" {
		t.Fatal("mapping perdu")
	}

	if err := Remove(root); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if _, ok, _ := Load(root); ok {
		t.Fatal("journal devrait avoir été supprimé")
	}
}
