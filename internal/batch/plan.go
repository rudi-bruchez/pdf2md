package batch

import (
	"crypto/sha256"
	"encoding/hex"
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

// Chunk découpe en lots d'au plus maxItems. maxItems <= 0 => un seul lot.
func Chunk(jobs []ocr.Job, maxItems int) [][]ocr.Job {
	if maxItems <= 0 || len(jobs) <= maxItems {
		return [][]ocr.Job{jobs}
	}
	var chunks [][]ocr.Job
	for i := 0; i < len(jobs); i += maxItems {
		end := i + maxItems
		if end > len(jobs) {
			end = len(jobs)
		}
		chunks = append(chunks, jobs[i:end])
	}
	return chunks
}
