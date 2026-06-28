package ocr

import (
	"strings"
	"testing"
)

func TestCleanPDFTextRejoint(t *testing.T) {
	in := "Ligne un\nqui continue\n\nAutre paragraphe\n"
	got := string(cleanPDFText([]byte(in)))
	want := "Ligne un qui continue\n\nAutre paragraphe\n"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestCleanPDFTextDecesure(t *testing.T) {
	in := "homéo-\nstasie du corps\n"
	got := string(cleanPDFText([]byte(in)))
	want := "homéostasie du corps\n"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestCleanPDFTextStripHeadersAndPageNumbers(t *testing.T) {
	page1 := "EN-TÊTE COURANT\n\nUn premier paragraphe.\n\n42\n"
	page2 := "EN-TÊTE COURANT\n\nUn second paragraphe.\n\n43\n"
	got := string(cleanPDFText([]byte(page1 + "\f" + page2)))
	if strings.Contains(got, "EN-TÊTE") {
		t.Fatalf("en-tête récurrent non retiré : %q", got)
	}
	if strings.Contains(got, "42") || strings.Contains(got, "43") {
		t.Fatalf("numéro de page non retiré : %q", got)
	}
	if !strings.Contains(got, "Un premier paragraphe.") || !strings.Contains(got, "Un second paragraphe.") {
		t.Fatalf("contenu perdu : %q", got)
	}
}
