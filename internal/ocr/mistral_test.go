package ocr

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMistralConvert(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/ocr" {
			t.Errorf("chemin = %s", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer k123" {
			t.Errorf("Authorization = %q", got)
		}
		body, _ := io.ReadAll(r.Body)
		var req map[string]any
		json.Unmarshal(body, &req)
		doc, _ := req["document"].(map[string]any)
		url, _ := doc["document_url"].(string)
		if !strings.HasPrefix(url, "data:application/pdf;base64,") {
			t.Errorf("document_url ne commence pas par le data URI attendu : %q", url)
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"pages":[{"index":0,"markdown":"page un"},{"index":1,"markdown":"page deux"}],"usage_info":{"pages_processed":2}}`)
	}))
	defer srv.Close()

	pdf := filepath.Join(t.TempDir(), "x.pdf")
	os.WriteFile(pdf, []byte("%PDF-1.4 fake"), 0o644)

	b, err := newMistral(Config{APIKey: "k123", BaseURL: srv.URL, HTTP: srv.Client()})
	if err != nil {
		t.Fatalf("newMistral: %v", err)
	}
	res, err := b.Convert(context.Background(), pdf, Options{Model: "mistral-ocr-latest", TableFormat: "markdown"})
	if err != nil {
		t.Fatalf("Convert: %v", err)
	}
	if res.PageCount != 2 {
		t.Errorf("PageCount = %d, attendu 2", res.PageCount)
	}
	if len(res.Pages) != 2 || res.Pages[0].Markdown != "page un" || res.Pages[1].Markdown != "page deux" {
		t.Errorf("Pages = %+v", res.Pages)
	}
	if res.Markdown != "page un\n\npage deux" {
		t.Errorf("Markdown = %q", res.Markdown)
	}
}

func TestMistralRegistered(t *testing.T) {
	if _, err := New("mistral", Config{APIKey: "k", BaseURL: "http://x"}); err != nil {
		t.Fatalf("mistral non enregistré : %v", err)
	}
}

func TestParseBatchOutputStreamsAllLines(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 1000; i++ {
		fmt.Fprintf(&b, `{"custom_id":"c%d","response":{"status_code":200,"body":{"pages":[{"index":0,"markdown":"p%d"}]}}}`+"\n", i, i)
	}
	res, err := parseBatchOutput(strings.NewReader(b.String()))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(res) != 1000 {
		t.Fatalf("got %d résultats, attendu 1000 (aucune troncature)", len(res))
	}
	if res[999].Result.Markdown != "p999" || res[999].Err != "" {
		t.Fatalf("dernière ligne = %+v", res[999])
	}
}

func TestParseBatchOutputCapturesHTTPError(t *testing.T) {
	line := `{"custom_id":"c1","response":{"status_code":429,"body":{"message":"rate limited"}}}` + "\n"
	res, err := parseBatchOutput(strings.NewReader(line))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(res) != 1 {
		t.Fatalf("got %d résultats, attendu 1", len(res))
	}
	if !strings.Contains(res[0].Err, "429") || !strings.Contains(res[0].Err, "rate limited") {
		t.Fatalf("Err = %q, attendu le code HTTP et le corps réel", res[0].Err)
	}
}

func TestParseBatchOutput2xxDecodes(t *testing.T) {
	line := `{"custom_id":"c1","response":{"status_code":200,"body":{"pages":[{"index":0,"markdown":"hi"}]}}}` + "\n"
	res, err := parseBatchOutput(strings.NewReader(line))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if res[0].Result.Markdown != "hi" || res[0].Err != "" {
		t.Fatalf("résultat 2xx = %+v", res[0])
	}
}

func TestOCRRequestBodyPages(t *testing.T) {
	withPages := ocrRequestBody("data:application/pdf;base64,AAA", Options{Pages: "1-3"})
	if withPages["pages"] != "1-3" {
		t.Errorf("pages = %v, attendu \"1-3\"", withPages["pages"])
	}
	noPages := ocrRequestBody("data:application/pdf;base64,AAA", Options{})
	if _, present := noPages["pages"]; present {
		t.Error("pages ne devrait pas être présent quand la valeur est vide")
	}
}
