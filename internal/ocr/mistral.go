package ocr

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

const defaultBaseURL = "https://api.mistral.ai"

func init() {
	Register("mistral", newMistral)
}

type mistral struct {
	apiKey  string
	baseURL string
	ua      string
	http    *http.Client
}

func newMistral(cfg Config) (Backend, error) {
	if cfg.APIKey == "" {
		return nil, fmt.Errorf("backend mistral : MISTRAL_API_KEY absente")
	}
	base := cfg.BaseURL
	if base == "" {
		base = defaultBaseURL
	}
	hc := cfg.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 5 * time.Minute}
	}
	ua := cfg.UserAgent
	if ua == "" {
		ua = "pdf2md"
	}
	return &mistral{apiKey: cfg.APIKey, baseURL: strings.TrimRight(base, "/"), ua: ua, http: hc}, nil
}

// ocrPage et ocrResponse reflètent la réponse documentée de /v1/ocr.
type ocrPage struct {
	Index    int    `json:"index"`
	Markdown string `json:"markdown"`
}

type ocrResponse struct {
	Pages     []ocrPage `json:"pages"`
	UsageInfo struct {
		PagesProcessed int `json:"pages_processed"`
	} `json:"usage_info"`
}

func (m *mistral) Convert(ctx context.Context, path string, opt Options) (Result, error) {
	uri, err := dataURI(path)
	if err != nil {
		return Result{}, err
	}
	reqBody := ocrRequestBody(uri, opt)
	raw, err := json.Marshal(reqBody)
	if err != nil {
		return Result{}, fmt.Errorf("encodage requête OCR : %w", err)
	}

	respBytes, err := m.doJSON(ctx, http.MethodPost, "/v1/ocr", raw)
	if err != nil {
		return Result{}, err
	}
	var resp ocrResponse
	if err := json.Unmarshal(respBytes, &resp); err != nil {
		return Result{}, fmt.Errorf("décodage réponse OCR : %w", err)
	}
	return resultFromOCR(resp), nil
}

// ocrRequestBody construit le corps JSON d'un appel OCR.
func ocrRequestBody(documentURL string, opt Options) map[string]any {
	model := opt.Model
	if model == "" {
		model = "mistral-ocr-latest"
	}
	tf := opt.TableFormat
	if tf == "" {
		tf = "markdown"
	}
	body := map[string]any{
		"model": model,
		"document": map[string]any{
			"type":         "document_url",
			"document_url": documentURL,
		},
		"table_format":         tf,
		"include_image_base64": opt.IncludeImages,
	}
	if opt.Pages != "" {
		body["pages"] = opt.Pages
	}
	return body
}

// resultFromOCR concatène les pages dans l'ordre d'index.
func resultFromOCR(resp ocrResponse) Result {
	parts := make([]string, 0, len(resp.Pages))
	for _, p := range resp.Pages {
		parts = append(parts, p.Markdown)
	}
	pages := resp.UsageInfo.PagesProcessed
	if pages == 0 {
		pages = len(resp.Pages)
	}
	return Result{Markdown: strings.Join(parts, "\n\n"), Pages: pages}
}

func dataURI(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("lecture du PDF %s : %w", path, err)
	}
	return "data:application/pdf;base64," + base64.StdEncoding.EncodeToString(data), nil
}

// doJSON exécute une requête JSON et renvoie le corps de réponse. Erreur si le
// code HTTP n'est pas 2xx. Ne journalise jamais la clé ni le corps.
func (m *mistral) doJSON(ctx context.Context, method, path string, body []byte) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, m.baseURL+path, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("construction requête %s : %w", path, err)
	}
	req.Header.Set("Authorization", "Bearer "+m.apiKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", m.ua)

	resp, err := m.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("appel %s : %w", path, err)
	}
	defer resp.Body.Close()
	out, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return nil, fmt.Errorf("lecture réponse %s : %w", path, err)
	}
	if resp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("%s : HTTP %d : %s", path, resp.StatusCode, snippet(out))
	}
	return out, nil
}

// snippet borne la taille d'un extrait d'erreur pour le log.
func snippet(b []byte) string {
	const max = 300
	if len(b) > max {
		return string(b[:max])
	}
	return string(b)
}
