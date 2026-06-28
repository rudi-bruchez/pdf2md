package ocr

import (
	"strconv"
	"strings"
	"unicode"
)

// maxHeaderLineLen : longueur max d'une ligne candidate en-tête/pied.
const maxHeaderLineLen = 80

// cleanPDFText nettoie le texte brut de lit/pdftotext : retire en-têtes/pieds et
// numéros de page (par page, séparées par le form-feed \f), recolle les césures,
// puis rejoint les lignes d'un même paragraphe (une ligne par paragraphe).
// Préserve le wording mot pour mot. Repris de pinakes/internal/convert/clean.go.
func cleanPDFText(raw []byte) []byte {
	pages := strings.Split(string(raw), "\f")
	drop := headerLines(pages)

	var lines []string
	for _, p := range pages {
		for _, ln := range strings.Split(p, "\n") {
			t := strings.TrimSpace(ln)
			if t != "" && (drop[t] || isPageNumber(t)) {
				continue
			}
			lines = append(lines, ln)
		}
	}
	return []byte(rejoinParagraphs(lines))
}

// headerLines repère les lignes courtes récurrentes (en-têtes/pieds) présentes
// sur au moins la moitié des pages (et au moins 2 pages).
func headerLines(pages []string) map[string]bool {
	if len(pages) < 2 {
		return nil
	}
	count := map[string]int{}
	for _, p := range pages {
		seen := map[string]bool{}
		for _, ln := range strings.Split(p, "\n") {
			t := strings.TrimSpace(ln)
			if t == "" || len(t) > maxHeaderLineLen || seen[t] {
				continue
			}
			seen[t] = true
			count[t]++
		}
	}
	threshold := (len(pages) + 1) / 2
	if threshold < 2 {
		threshold = 2
	}
	drop := map[string]bool{}
	for t, n := range count {
		if n >= threshold {
			drop[t] = true
		}
	}
	return drop
}

// isPageNumber renvoie vrai si la ligne (déjà trim) n'est qu'un entier.
func isPageNumber(t string) bool {
	if t == "" {
		return false
	}
	_, err := strconv.Atoi(t)
	return err == nil
}

// rejoinParagraphs recolle les césures en fin de ligne et fusionne les lignes
// consécutives non vides en un seul paragraphe ; une ligne vide sépare deux
// paragraphes.
func rejoinParagraphs(lines []string) string {
	var paras []string
	var para strings.Builder
	flush := func() {
		if para.Len() > 0 {
			paras = append(paras, para.String())
			para.Reset()
		}
	}
	for _, ln := range lines {
		t := strings.TrimSpace(ln)
		if t == "" {
			flush()
			continue
		}
		if para.Len() == 0 {
			para.WriteString(t)
			continue
		}
		cur := para.String()
		if endsHyphenatedWord(cur) && startsLower(t) {
			para.Reset()
			para.WriteString(strings.TrimSuffix(cur, "-"))
			para.WriteString(t)
		} else {
			para.WriteByte(' ')
			para.WriteString(t)
		}
	}
	flush()
	if len(paras) == 0 {
		return ""
	}
	return strings.Join(paras, "\n\n") + "\n"
}

// endsHyphenatedWord : s finit par « lettre- » (césure probable).
func endsHyphenatedWord(s string) bool {
	rs := []rune(s)
	return len(rs) >= 2 && rs[len(rs)-1] == '-' && unicode.IsLetter(rs[len(rs)-2])
}

// startsLower : la première rune de s est une minuscule.
func startsLower(s string) bool {
	for _, r := range s {
		return unicode.IsLower(r)
	}
	return false
}
