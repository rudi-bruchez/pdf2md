package batch

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"

	"pachadata.com/pdf2md/v2/internal/ocr"
)

// CustomID dérive un identifiant stable d'un PDF, indépendant du contenu, à
// partir de son chemin relatif à root.
func CustomID(root, pdfPath string) string {
	rel, err := filepath.Rel(root, pdfPath)
	if err != nil {
		rel = pdfPath
	}
	sum := sha256.Sum256([]byte(rel))
	return "doc::" + hex.EncodeToString(sum[:])[:16]
}

// PlanJobs construit les jobs en préservant l'ordre d'entrée.
func PlanJobs(root string, pdfPaths []string) []ocr.Job {
	jobs := make([]ocr.Job, 0, len(pdfPaths))
	for _, p := range pdfPaths {
		jobs = append(jobs, ocr.Job{CustomID: CustomID(root, p), Path: p})
	}
	return jobs
}

// jsonlOverheadBytes majore l'enveloppe JSON d'une ligne batch (custom_id, body,
// préfixe data-URI, modèle, table_format). Marge volontaire : l'enveloppe réelle
// est d'environ 210 octets, on garde ~2x pour absorber un modèle ou des options
// plus longs et rester conservateur (surestimer plutôt que sous-estimer).
const jsonlOverheadBytes = 512

// EstimateLineBytes estime la taille de la ligne JSONL d'un document à partir de
// la taille du fichier : base64 (~4/3) plus un surcoût d'enveloppe fixe.
func EstimateLineBytes(fileSize int64) int64 {
	base64Len := 4 * ((fileSize + 2) / 3) // 4*ceil(n/3)
	return base64Len + jsonlOverheadBytes
}

// ChunkBySize découpe les jobs en lots bornés par le nombre (maxItems, <=0 = pas
// de borne) et par la taille approximative du JSONL (maxBytes, <=0 = pas de
// borne). Un document seul dont la ligne dépasse maxBytes forme son propre lot.
// L'ordre des jobs est préservé ; à entrée identique, découpage identique.
func ChunkBySize(jobs []ocr.Job, maxItems int, maxBytes int) [][]ocr.Job {
	if len(jobs) == 0 {
		return nil
	}
	var chunks [][]ocr.Job
	var cur []ocr.Job
	var curBytes int64
	for _, j := range jobs {
		line := EstimateLineBytes(fileSize(j.Path))
		overItems := maxItems > 0 && len(cur)+1 > maxItems
		overBytes := maxBytes > 0 && curBytes+line > int64(maxBytes)
		if len(cur) > 0 && (overItems || overBytes) {
			chunks = append(chunks, cur)
			cur = nil
			curBytes = 0
		}
		cur = append(cur, j)
		curBytes += line
	}
	if len(cur) > 0 {
		chunks = append(chunks, cur)
	}
	return chunks
}

// fileSize renvoie la taille du fichier, ou 0 s'il est illisible. Le 0 ne sert
// qu'au placement dans un lot ; un fichier réellement illisible fera échouer la
// soumission du lot à la lecture du PDF (et donc le run), comportement hérité du
// P0, non isolé par document.
func fileSize(path string) int64 {
	info, err := os.Stat(path)
	if err != nil {
		return 0
	}
	return info.Size()
}
