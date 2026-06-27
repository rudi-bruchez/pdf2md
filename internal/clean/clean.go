// Package clean fusionne les pages OCR et normalise le Markdown de façon
// conservatrice : on préserve la structure rendue par l'OCR plutôt que de
// surcorriger.
package clean

import (
	"regexp"
	"strings"
)

var (
	blankRun = regexp.MustCompile(`\n{3,}`)
	// Césure : un mot se termine par "-" en fin de ligne, la ligne suivante
	// commence par une minuscule. On ne touche pas aux tableaux (lignes "|...").
	hyphenEOL = regexp.MustCompile(`([\p{L}])-\n(\p{Ll})`)
)

// Render fusionne les pages dans l'ordre puis normalise. raw désactive la
// dé-césure (mais pas la normalisation des fins de ligne).
func Render(pages []string, raw bool) string {
	joined := strings.Join(pages, "\n\n")
	out := normalize(joined)
	if !raw {
		out = dehyphenate(out)
	}
	if !strings.HasSuffix(out, "\n") {
		out += "\n"
	}
	return out
}

func normalize(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")

	lines := strings.Split(s, "\n")
	for i, ln := range lines {
		lines[i] = strings.TrimRight(ln, " \t")
	}
	s = strings.Join(lines, "\n")

	s = blankRun.ReplaceAllString(s, "\n\n")
	return strings.TrimRight(s, "\n") + "\n"
}

// dehyphenate joint un mot coupé en fin de ligne, sauf à l'intérieur d'un
// tableau (lignes commençant par "|").
func dehyphenate(s string) string {
	if strings.Contains(s, "|") {
		// Prudence : on ne dé-césure que si la ligne coupée n'est pas une
		// ligne de tableau. Le motif ne capture pas les "|", donc une césure
		// au sein d'une cellule reste intacte par construction du motif.
	}
	return hyphenEOL.ReplaceAllString(s, "$1$2")
}
