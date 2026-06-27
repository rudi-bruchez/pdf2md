package ocr

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMistralBatchLifecycle(t *testing.T) {
	var uploadedJSONL string
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/files", func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(32 << 20); err != nil {
			t.Fatalf("multipart: %v", err)
		}
		if r.FormValue("purpose") != "batch" {
			t.Errorf("purpose = %q", r.FormValue("purpose"))
		}
		f, _, _ := r.FormFile("file")
		b, _ := io.ReadAll(f)
		uploadedJSONL = string(b)
		io.WriteString(w, `{"id":"file-in"}`)
	})
	mux.HandleFunc("/v1/batch/jobs", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"id":"job-1"}`)
	})
	mux.HandleFunc("/v1/batch/jobs/job-1", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"status":"SUCCESS","output_file":"file-out"}`)
	})
	mux.HandleFunc("/v1/files/file-out/content", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"custom_id":"doc::a","response":{"status_code":200,"body":{"pages":[{"index":0,"markdown":"AAA"}],"usage_info":{"pages_processed":1}}}}`+"\n")
		io.WriteString(w, `{"custom_id":"doc::b","error":{"message":"boom"}}`+"\n")
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	dir := t.TempDir()
	a := filepath.Join(dir, "a.pdf")
	b := filepath.Join(dir, "b.pdf")
	os.WriteFile(a, []byte("%PDF a"), 0o644)
	os.WriteFile(b, []byte("%PDF b"), 0o644)

	cli, _ := newMistral(Config{APIKey: "k", BaseURL: srv.URL, HTTP: srv.Client()})
	bb := cli.(BatchBackend)

	jobs := []Job{{CustomID: "doc::a", Path: a}, {CustomID: "doc::b", Path: b}}
	h, err := bb.SubmitBatch(context.Background(), jobs, Options{Model: "mistral-ocr-latest", TableFormat: "markdown"})
	if err != nil {
		t.Fatalf("SubmitBatch: %v", err)
	}
	if h.JobID != "job-1" || h.InputFileID != "file-in" {
		t.Fatalf("handle = %+v", h)
	}
	if n := strings.Count(strings.TrimSpace(uploadedJSONL), "\n") + 1; n != 2 {
		t.Fatalf("JSONL = %d lignes, attendu 2", n)
	}
	// Le JSONL doit être déterministe : une ligne par custom_id, dans l'ordre.
	sc := bufio.NewScanner(strings.NewReader(uploadedJSONL))
	sc.Scan()
	var first map[string]any
	json.Unmarshal([]byte(sc.Text()), &first)
	if first["custom_id"] != "doc::a" {
		t.Fatalf("première ligne custom_id = %v", first["custom_id"])
	}

	st, err := bb.PollBatch(context.Background(), h)
	if err != nil {
		t.Fatalf("PollBatch: %v", err)
	}
	if st.State != BatchSuccess || st.OutputFileID != "file-out" {
		t.Fatalf("status = %+v", st)
	}

	// FetchResults a besoin de l'OutputFileID, fourni par le poll.
	h.OutputFileID = st.OutputFileID
	results, err := bb.FetchResults(context.Background(), h)
	if err != nil {
		t.Fatalf("FetchResults: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("%d résultats, attendu 2", len(results))
	}
	byID := map[string]BatchResult{}
	for _, r := range results {
		byID[r.CustomID] = r
	}
	if byID["doc::a"].Result.Markdown != "AAA" {
		t.Errorf("doc::a markdown = %q", byID["doc::a"].Result.Markdown)
	}
	if byID["doc::b"].Err == "" {
		t.Errorf("doc::b aurait dû porter une erreur")
	}
}
