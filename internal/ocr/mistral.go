package ocr

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"sort"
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
	uri, sum, err := dataURIAndHash(path)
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
	res := resultFromOCR(resp)
	res.SourceSHA256 = sum
	return res, nil
}

// ocrRequestBody construit le corps JSON d'un appel OCR.
func ocrRequestBody(documentURL string, opt Options) map[string]any {
	model := opt.Model
	if model == "" {
		model = DefaultModel
	}
	tf := opt.TableFormat
	if tf == "" {
		tf = DefaultTableFormat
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

// resultFromOCR fusionne les pages dans l'ordre d'index et conserve le détail
// par page.
func resultFromOCR(resp ocrResponse) Result {
	sort.Slice(resp.Pages, func(i, j int) bool { return resp.Pages[i].Index < resp.Pages[j].Index })
	parts := make([]string, 0, len(resp.Pages))
	pages := make([]Page, 0, len(resp.Pages))
	for _, p := range resp.Pages {
		parts = append(parts, p.Markdown)
		pages = append(pages, Page{Index: p.Index, Markdown: p.Markdown})
	}
	count := resp.UsageInfo.PagesProcessed
	if count == 0 {
		count = len(resp.Pages)
	}
	return Result{Markdown: strings.Join(parts, "\n\n"), PageCount: count, Pages: pages}
}

func dataURI(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("lecture du PDF %s : %w", path, err)
	}
	return "data:application/pdf;base64," + base64.StdEncoding.EncodeToString(data), nil
}

// dataURIAndHash lit le PDF une seule fois et renvoie le data-URI base64 et le
// sha256 hexadécimal des octets source.
func dataURIAndHash(path string) (uri, sum string, err error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", "", fmt.Errorf("lecture du PDF %s : %w", path, err)
	}
	h := sha256.Sum256(data)
	return "data:application/pdf;base64," + base64.StdEncoding.EncodeToString(data), hex.EncodeToString(h[:]), nil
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

// SubmitBatch construit le JSONL, l'uploade (purpose=batch), puis crée le job.
func (m *mistral) SubmitBatch(ctx context.Context, jobs []Job, opt Options) (BatchHandle, error) {
	mapping := make(map[string]string, len(jobs))
	jsonl, err := buildJSONL(jobs, opt, mapping)
	if err != nil {
		return BatchHandle{}, err
	}
	fileID, err := m.uploadBatchFile(ctx, jsonl)
	if err != nil {
		return BatchHandle{}, err
	}
	model := opt.Model
	if model == "" {
		model = DefaultModel
	}
	createBody, _ := json.Marshal(map[string]any{
		"input_files": []string{fileID},
		"endpoint":    "/v1/ocr",
		"model":       model,
	})
	respBytes, err := m.doJSON(ctx, http.MethodPost, "/v1/batch/jobs", createBody)
	if err != nil {
		return BatchHandle{}, err
	}
	var created struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(respBytes, &created); err != nil {
		return BatchHandle{}, fmt.Errorf("décodage création job : %w", err)
	}
	return BatchHandle{JobID: created.ID, InputFileID: fileID, Mapping: mapping}, nil
}

// buildJSONL écrit une ligne {custom_id, body} par job, dans l'ordre des jobs,
// et remplit mapping custom_id -> chemin. Déterministe.
func buildJSONL(jobs []Job, opt Options, mapping map[string]string) ([]byte, error) {
	var buf bytes.Buffer
	for _, j := range jobs {
		uri, err := dataURI(j.Path)
		if err != nil {
			return nil, err
		}
		line, err := json.Marshal(map[string]any{
			"custom_id": j.CustomID,
			"body":      ocrRequestBody(uri, opt),
		})
		if err != nil {
			return nil, fmt.Errorf("encodage ligne JSONL : %w", err)
		}
		buf.Write(line)
		buf.WriteByte('\n')
		mapping[j.CustomID] = j.Path
	}
	return buf.Bytes(), nil
}

func (m *mistral) uploadBatchFile(ctx context.Context, jsonl []byte) (string, error) {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	if err := mw.WriteField("purpose", "batch"); err != nil {
		return "", err
	}
	fw, err := mw.CreateFormFile("file", "batch.jsonl")
	if err != nil {
		return "", err
	}
	if _, err := fw.Write(jsonl); err != nil {
		return "", err
	}
	if err := mw.Close(); err != nil {
		return "", err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, m.baseURL+"/v1/files", &body)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+m.apiKey)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("User-Agent", m.ua)

	resp, err := m.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("upload batch : %w", err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode/100 != 2 {
		return "", fmt.Errorf("upload batch : HTTP %d : %s", resp.StatusCode, snippet(out))
	}
	var f struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(out, &f); err != nil {
		return "", fmt.Errorf("décodage upload : %w", err)
	}
	return f.ID, nil
}

// PollBatch interroge l'état d'un job batch.
func (m *mistral) PollBatch(ctx context.Context, h BatchHandle) (BatchStatus, error) {
	respBytes, err := m.doJSON(ctx, http.MethodGet, "/v1/batch/jobs/"+h.JobID, nil)
	if err != nil {
		return BatchStatus{}, err
	}
	var job struct {
		Status     string `json:"status"`
		OutputFile string `json:"output_file"`
		ErrorFile  string `json:"error_file"`
	}
	if err := json.Unmarshal(respBytes, &job); err != nil {
		return BatchStatus{}, fmt.Errorf("décodage statut job : %w", err)
	}
	st := BatchStatus{OutputFileID: job.OutputFile, ErrorFileID: job.ErrorFile}
	switch job.Status {
	case "QUEUED", "RUNNING":
		st.State = BatchRunning
	case "SUCCESS":
		st.State = BatchSuccess
	default:
		st.State = BatchFailed
	}
	return st, nil
}

// doStream exécute une requête et renvoie la réponse ouverte pour une lecture
// en flux ; l'appelant DOIT fermer resp.Body. Erreur (extrait borné à 1 Mo) si
// le code HTTP n'est pas 2xx. Ne journalise jamais la clé.
func (m *mistral) doStream(ctx context.Context, method, path string, body []byte) (*http.Response, error) {
	var r io.Reader
	if body != nil {
		r = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, m.baseURL+path, r)
	if err != nil {
		return nil, fmt.Errorf("construction requête %s : %w", path, err)
	}
	req.Header.Set("Authorization", "Bearer "+m.apiKey)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", m.ua)

	resp, err := m.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("appel %s : %w", path, err)
	}
	if resp.StatusCode/100 != 2 {
		out, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		return nil, fmt.Errorf("%s : HTTP %d : %s", path, resp.StatusCode, snippet(out))
	}
	return resp, nil
}

// FetchResults récupère et décode la sortie JSONL d'un job batch terminé, en
// streaming (aucune troncature de la sortie complète).
func (m *mistral) FetchResults(ctx context.Context, h BatchHandle) ([]BatchResult, error) {
	resp, err := m.doStream(ctx, http.MethodGet, "/v1/files/"+h.OutputFileID+"/content", nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return parseBatchOutput(resp.Body)
}

// parseBatchOutput décode chaque ligne JSONL de la sortie d'un job batch, en
// flux. Le buffer par-ligne (64 Mo) borne un document, pas la sortie complète.
func parseBatchOutput(r io.Reader) ([]BatchResult, error) {
	var out []BatchResult
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 1<<20), 64<<20) // lignes JSONL longues (images base64)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var rec struct {
			CustomID string `json:"custom_id"`
			Error    *struct {
				Message string `json:"message"`
			} `json:"error"`
			Response *struct {
				StatusCode int             `json:"status_code"`
				Body       json.RawMessage `json:"body"`
			} `json:"response"`
		}
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			return nil, fmt.Errorf("décodage ligne de sortie batch : %w", err)
		}
		br := BatchResult{CustomID: rec.CustomID}
		switch {
		case rec.Error != nil:
			br.Err = rec.Error.Message
		case rec.Response != nil && rec.Response.StatusCode/100 == 2:
			var body ocrResponse
			if err := json.Unmarshal(rec.Response.Body, &body); err != nil {
				br.Err = fmt.Sprintf("décodage corps batch (custom_id %s) : %v", rec.CustomID, err)
			} else {
				br.Result = resultFromOCR(body)
			}
		case rec.Response != nil:
			br.Err = fmt.Sprintf("HTTP %d : %s", rec.Response.StatusCode, snippet(rec.Response.Body))
		default:
			br.Err = "réponse batch sans corps exploitable"
		}
		out = append(out, br)
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("lecture sortie batch : %w", err)
	}
	return out, nil
}
