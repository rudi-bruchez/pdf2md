// Package ocr définit l'abstraction backend (par document et, en option, par
// lot batch) et ses types partagés. Une seule implémentation existe en P0
// (Mistral), mais l'interface est le point d'extension pour d'autres clients.
package ocr

import (
	"context"
	"net/http"
)

// Défauts partagés du backend OCR cloud, référencés par les flags CLI et la
// construction de requête.
const (
	DefaultModel       = "mistral-ocr-latest"
	DefaultTableFormat = "markdown"
)

// Page est le markdown OCR d'une page, repéré par son index.
type Page struct {
	Index    int    `json:"index"`
	Markdown string `json:"markdown"`
}

// Result est la sortie OCR d'un document : markdown fusionné, nombre de pages,
// le markdown par page (pour un éventuel sidecar), et le hash du PDF source.
type Result struct {
	Markdown     string
	PageCount    int
	Pages        []Page
	SourceSHA256 string // hash sha256 du PDF source, rempli par le chemin sync (F9)
}

// Options porte les paramètres de rendu influents.
type Options struct {
	Model         string
	TableFormat   string // "markdown" par défaut
	IncludeImages bool   // include_image_base64
	Pages         string // sous-ensemble de pages (ex. 1-10) ; mode fichier unique
	Raw           bool   // ne pas nettoyer
	Lang          string // langue OCR du backend local (format Tesseract, ex. fra)
}

// Config configure un client backend.
type Config struct {
	APIKey    string
	BaseURL   string
	UserAgent string
	HTTP      *http.Client // injectable pour les tests ; nil = client par défaut
}

// Job associe un identifiant stable à un chemin PDF pour le mode batch.
type Job struct {
	CustomID string
	Path     string
}

// BatchHandle référence un job batch soumis et son mapping custom_id -> chemin.
type BatchHandle struct {
	JobID        string
	InputFileID  string
	OutputFileID string
	Mapping      map[string]string
}

// BatchState est l'état terminal ou non d'un job batch.
type BatchState string

const (
	BatchRunning BatchState = "running"
	BatchSuccess BatchState = "success"
	BatchFailed  BatchState = "failed"
)

// BatchStatus est le résultat d'un poll.
type BatchStatus struct {
	State        BatchState
	OutputFileID string
	ErrorFileID  string
}

// BatchResult rattache une ligne de sortie à son document d'origine.
type BatchResult struct {
	CustomID string
	Result   Result
	Err      string // non vide si ce document a échoué
}

// Backend convertit un document en markdown.
type Backend interface {
	Convert(ctx context.Context, path string, opt Options) (Result, error)
}

// BatchBackend ajoute la capacité de traiter un lot de documents.
type BatchBackend interface {
	Backend
	SubmitBatch(ctx context.Context, jobs []Job, opt Options) (BatchHandle, error)
	PollBatch(ctx context.Context, h BatchHandle) (BatchStatus, error)
	FetchResults(ctx context.Context, h BatchHandle) ([]BatchResult, error)
}
