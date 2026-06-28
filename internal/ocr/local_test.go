package ocr

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// fakeLit renvoie un *exec.Cmd qui ré-exécute le binaire de test en mode helper,
// pour simuler `lit` sans l'installer.
func fakeLit(ctx context.Context, name string, args ...string) *exec.Cmd {
	cs := append([]string{"-test.run=TestHelperLit", "--", name}, args...)
	cmd := exec.CommandContext(ctx, os.Args[0], cs...)
	cmd.Env = append(os.Environ(), "GO_WANT_HELPER=1")
	return cmd
}

func fakeLitFail(ctx context.Context, name string, args ...string) *exec.Cmd {
	cs := append([]string{"-test.run=TestHelperLit", "--", name}, args...)
	cmd := exec.CommandContext(ctx, os.Args[0], cs...)
	cmd.Env = append(os.Environ(), "GO_WANT_HELPER=1", "GO_HELPER_FAIL=1")
	return cmd
}

// TestHelperLit n'est pas un vrai test : exécuté comme sous-processus par fakeLit,
// il émule la sortie texte de `lit` (2 pages, en-tête récurrent, numéros de page).
func TestHelperLit(t *testing.T) {
	if os.Getenv("GO_WANT_HELPER") != "1" {
		return
	}
	if os.Getenv("GO_HELPER_FAIL") == "1" {
		fmt.Fprintln(os.Stderr, "lit: échec simulé")
		os.Exit(1)
	}
	fmt.Fprint(os.Stdout, "EN-TÊTE\n\nPremier paragraphe\nqui continue.\n\n1\n\fEN-TÊTE\n\nSecond paragraphe.\n\n2\n")
	os.Exit(0)
}

func TestLocalConvert(t *testing.T) {
	orig := execCommand
	execCommand = fakeLit
	defer func() { execCommand = orig }()

	l := &local{}
	res, err := l.Convert(context.Background(), "x.pdf", Options{Lang: "fra"})
	if err != nil {
		t.Fatalf("Convert: %v", err)
	}
	if strings.Contains(res.Markdown, "EN-TÊTE") {
		t.Errorf("en-tête non retiré : %q", res.Markdown)
	}
	if !strings.Contains(res.Markdown, "Premier paragraphe qui continue.") {
		t.Errorf("paragraphe non rejoint : %q", res.Markdown)
	}
	if res.PageCount != 2 {
		t.Errorf("PageCount = %d, attendu 2", res.PageCount)
	}
}

func TestLocalConvertRaw(t *testing.T) {
	orig := execCommand
	execCommand = fakeLit
	defer func() { execCommand = orig }()

	l := &local{}
	res, err := l.Convert(context.Background(), "x.pdf", Options{Raw: true})
	if err != nil {
		t.Fatalf("Convert: %v", err)
	}
	if !strings.Contains(res.Markdown, "EN-TÊTE") {
		t.Errorf("--raw devrait préserver le texte brut : %q", res.Markdown)
	}
}

func TestLocalConvertExecError(t *testing.T) {
	orig := execCommand
	execCommand = fakeLitFail
	defer func() { execCommand = orig }()

	l := &local{}
	if _, err := l.Convert(context.Background(), "x.pdf", Options{}); err == nil {
		t.Error("un échec de lit devrait remonter une erreur")
	}
}

func TestNewLocalMissingLit(t *testing.T) {
	orig := lookPath
	lookPath = func(string) (string, error) { return "", errors.New("introuvable") }
	defer func() { lookPath = orig }()
	if _, err := newLocal(Config{}); err == nil {
		t.Error("lit absent devrait renvoyer une erreur")
	}
}

func TestNewLocalRegistered(t *testing.T) {
	orig := lookPath
	lookPath = func(string) (string, error) { return "/usr/bin/lit", nil }
	defer func() { lookPath = orig }()
	b, err := New("local", Config{})
	if err != nil {
		t.Fatalf("New(local): %v", err)
	}
	if _, ok := b.(*local); !ok {
		t.Errorf("type %T, attendu *local", b)
	}
}

func TestNbPages(t *testing.T) {
	if got := nbPages(nil); got != 0 {
		t.Fatalf("nbPages(nil) = %d, attendu 0", got)
	}
	if got := nbPages([]byte("   \n\t")); got != 0 {
		t.Fatalf("nbPages(blanc) = %d, attendu 0", got)
	}
	if got := nbPages([]byte("a")); got != 1 {
		t.Fatalf("nbPages(\"a\") = %d, attendu 1", got)
	}
	if got := nbPages([]byte("a\fb")); got != 2 {
		t.Fatalf("nbPages(\"a\\fb\") = %d, attendu 2", got)
	}
}
