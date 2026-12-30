// [INPUT]: 依赖临时 SQLite、HTTP 测试服务和合成 PDF。
// [OUTPUT]: 验证上传、重试、持久化、原件和结果导出。
// [POS]: 工作台从浏览器入口到 OCR 协议的回归测试。
// [PROTOCOL]: 变更时更新此头部，然后检查 CLAUDE.md

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const pdfFixture = "%PDF-1.4\nworkbench fixture\n%%EOF"

func testStore(t *testing.T) (*store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "workbench ? test.sqlite3")
	store, err := openStore(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.db.Close() })
	return store, path
}

func browserRequest(app http.Handler, method, path string, headers map[string]string, body io.Reader) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://127.0.0.1:8090"+path, body)
	for name, value := range headers {
		r.Header.Set(name, value)
	}
	w := httptest.NewRecorder()
	app.ServeHTTP(w, r)
	return w
}

func uploadFixture(t *testing.T, app http.Handler, name, content string) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, err := form.CreateFormFile("file", name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(part, content); err != nil {
		t.Fatal(err)
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	return browserRequest(app, http.MethodPost, "/jobs",
		map[string]string{"Content-Type": form.FormDataContentType()}, &body)
}

func TestUploadRetryPreviewAndExports(t *testing.T) {
	var attempts atomic.Int32
	markdown := "## 识别报告\n\n<table><tr><td rowspan=\"2\">12</td></tr></table>\n\n" +
		"<script>invalid()</script>\n\n<img src=\"https://example.invalid/remote.png\">"
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/ocr/parse" || r.Method != http.MethodPost || r.ContentLength <= int64(len(pdfFixture)) {
			t.Error("incorrect upstream HTTP request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		file, handler, err := r.FormFile("file")
		if err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		defer file.Close()
		defer r.MultipartForm.RemoveAll()
		if data, err := io.ReadAll(file); err != nil || string(data) != pdfFixture || handler.Filename != "研报.pdf" {
			t.Errorf("incorrect upstream file: %s %v", handler.Filename, err)
		}
		if attempts.Add(1) == 1 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{
			"model": "dtocr-1.0", "source": "upstream.pdf", "page_count": 2, "markdown": markdown + "\n\n",
			"pages": []page{
				{ID: 1, Width: 1400, Height: 1700, Markdown: markdown,
					Blocks: []block{{Type: "table", BBox: []int{0, 2, 50, 60}, Content: "<table></table>"}}},
				{ID: 2, Width: 1400, Height: 1700, Blocks: []block{}},
			},
			"metadata": map[string]any{"blank_pages": []int{2}, "empty_regions": 1,
				"key": "private-vllm-host", "url": "private-vllm-host", "version": "1.0.1",
				"task": "document", "model": "dtocr-1.0", "recognition_backend": "transformers-cpu",
				"dpi": 200, "page_rules": false,
				"source_size": 42, "generation": map[string]any{"max_tokens": 512, "url": "private-vllm-host"}},
		})
	}))
	defer backend.Close()
	client, err := newOCRClient(backend.URL+"/ocr", time.Second)
	if err != nil {
		t.Fatal(err)
	}

	s, _ := testStore(t)
	app := newApp(s, &ocrClient{}).routes(8090)
	got := uploadFixture(t, app, "研报.pdf", pdfFixture)
	if got.Code != http.StatusSeeOther {
		t.Fatalf("upload: %d, %s", got.Code, got.Body)
	}
	location := got.Header().Get("Location")
	status := func() jobState {
		reply := browserRequest(app, http.MethodGet, location+"/status", nil, nil)
		var state jobState
		if err := json.Unmarshal(reply.Body.Bytes(), &state); err != nil {
			t.Fatal(err)
		}
		return state
	}
	if state := status(); state != queued {
		t.Fatalf("pending state = %s", state)
	}

	claimAndRun := func() {
		t.Helper()
		j, err := s.claim(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		runJob(t.Context(), s, client, j)
	}
	claimAndRun()
	if state := status(); state != failed {
		t.Fatalf("failure state = %s", state)
	}
	for range 2 {
		got := browserRequest(app, http.MethodPost, location+"/retry", nil, nil)
		if got.Code != http.StatusSeeOther {
			t.Fatalf("retry: %d", got.Code)
		}
	}
	claimAndRun()
	if state := status(); state != succeeded {
		t.Fatalf("final state = %s", state)
	}
	if attempts.Load() != 2 {
		t.Fatalf("upstream attempts: %d", attempts.Load())
	}

	preview := browserRequest(app, http.MethodGet, location, nil, nil)
	for _, text := range []string{"识别报告", "rowspan=\"2\"", "空白页", "1 个区域", "page=2", "1 个区块"} {
		if preview.Code != http.StatusOK || !strings.Contains(preview.Body.String(), text) {
			t.Errorf("preview missing %q (status %d)", text, preview.Code)
		}
	}
	for _, text := range []string{"<script>invalid()", "<img src=\"https://example.invalid", "private-vllm-host"} {
		if strings.Contains(preview.Body.String(), text) {
			t.Errorf("preview emitted %q", text)
		}
	}
	second := browserRequest(app, http.MethodGet, location+"?page=2", nil, nil)
	if second.Code != http.StatusOK || !strings.Contains(second.Body.String(), "original#page=2") ||
		!strings.Contains(second.Body.String(), "这页没有可预览") {
		t.Errorf("second page missing: %d", second.Code)
	}
	for _, query := range []string{"0", "-1", "3", "invalid"} {
		if got := browserRequest(app, http.MethodGet, location+"?page="+query, nil, nil); got.Code != http.StatusNotFound {
			t.Errorf("page=%s: got %d", query, got.Code)
		}
	}
	original := browserRequest(app, http.MethodGet, location+"/original", map[string]string{"Range": "bytes=0-7"}, nil)
	if original.Code != http.StatusPartialContent || original.Body.String() != "%PDF-1.4" {
		t.Errorf("original range: %d, %s", original.Code, original.Body)
	}
	md := browserRequest(app, http.MethodGet, location+"/download/md", nil, nil)
	if md.Code != http.StatusOK || md.Body.String() != markdown+"\n\n" ||
		!strings.HasPrefix(md.Header().Get("Content-Disposition"), "attachment") {
		t.Errorf("unexpected Markdown download: %d", md.Code)
	}
	js := browserRequest(app, http.MethodGet, location+"/download/json", nil, nil)
	var doc document
	if err := json.Unmarshal(js.Body.Bytes(), &doc); err != nil || doc.Source != "研报.pdf" ||
		len(doc.Pages) != 2 || len(doc.Pages[0].Blocks) != 1 || len(doc.Pages[0].Blocks[0].BBox) != 4 ||
		doc.Pages[0].Blocks[0].BBox[3] != 60 || strings.Contains(js.Body.String(), "private-vllm-host") {
		t.Fatalf("unexpected JSON download: %v %s", err, js.Body.String())
	}
	m := doc.Metadata
	if m.Version != "1.0.1" || m.Task != "document" || m.Model != "dtocr-1.0" || m.DPI != 200 ||
		m.RecognitionBackend != "transformers-cpu" || m.PageRules == nil || *m.PageRules || m.SourceSize != 42 ||
		m.Generation == nil || m.Generation.MaxTokens != 512 {
		t.Errorf("metadata missing from export: %s", js.Body.String())
	}
}

func TestQueueAndRestartRecovery(t *testing.T) {
	s, dbPath := testStore(t)
	for i := range queueLimit {
		if _, err := s.create(t.Context(), fmt.Sprintf("%d.pdf", i), "application/pdf", []byte(pdfFixture)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.create(t.Context(), "over.pdf", "application/pdf", []byte(pdfFixture)); !errors.Is(err, errQueueFull) {
		t.Fatalf("expected full queue, got %v", err)
	}
	original, err := s.claim(t.Context())
	if err != nil || original.Name != "0.pdf" {
		t.Fatalf("first job: %v %v", original, err)
	}
	if err := s.db.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := openStore(t.Context(), dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.db.Close()
	job, err := reopened.get(t.Context(), original.ID)
	if err != nil || job.State != interrupted || !job.CanRetry {
		t.Fatalf("recovered job: %v %v", job, err)
	}
	if ok, err := reopened.retry(t.Context(), job.ID); err != nil || !ok {
		t.Fatalf("retry recovered job: %v %v", ok, err)
	}
	next, err := reopened.claim(t.Context())
	if err != nil || next.Name != "1.pdf" {
		t.Fatalf("next job: %v %v", next, err)
	}
}

func TestUploadBoundaries(t *testing.T) {
	s, _ := testStore(t)
	app := newApp(s, &ocrClient{}).routes(8090)
	for _, item := range []struct {
		name, content string
		code          int
	}{
		{"not-supported.txt", pdfFixture, http.StatusUnsupportedMediaType},
		{"not-really.png", pdfFixture, http.StatusUnsupportedMediaType},
		{"empty.pdf", "", http.StatusUnsupportedMediaType},
		{"bom.pdf", "\xef\xbb\xbf" + pdfFixture, http.StatusSeeOther},
		{"newline.pdf", "\n" + pdfFixture, http.StatusSeeOther},
		{"spaces.pdf", "   " + pdfFixture, http.StatusSeeOther},
		{"last-header.pdf", strings.Repeat("x", 1024-len("%PDF-")) + pdfFixture, http.StatusSeeOther},
		{"late-header.pdf", strings.Repeat("x", 1024-len("%PDF-")+1) + pdfFixture, http.StatusUnsupportedMediaType},
		{"outside-window.pdf", strings.Repeat("x", 1024) + pdfFixture, http.StatusUnsupportedMediaType},
		{"png-renamed.pdf", "\x89PNG\r\n\x1a\n", http.StatusUnsupportedMediaType},
		{"exact.pdf", pdfFixture + strings.Repeat("x", (fallbackUploadMiB*mebibyte)-len(pdfFixture)), http.StatusSeeOther},
		{"too-big.pdf", pdfFixture + strings.Repeat("x", (fallbackUploadMiB*mebibyte)), http.StatusRequestEntityTooLarge},
	} {
		if reply := uploadFixture(t, app, item.name, item.content); reply.Code != item.code {
			t.Errorf("%s: got %d, want %d", item.name, reply.Code, item.code)
		}
	}
	r := httptest.NewRequest(http.MethodGet, "http://example.invalid:8090/", nil)
	w := httptest.NewRecorder()
	app.ServeHTTP(w, r)
	if w.Code != http.StatusMisdirectedRequest {
		t.Errorf("unexpected host accepted: %d", w.Code)
	}
	r = httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8090/jobs", nil)
	r.Header.Set("Origin", "https://example.invalid")
	r.Header.Set("Sec-Fetch-Site", "cross-site")
	w = httptest.NewRecorder()
	app.ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Errorf("cross-origin submission accepted: %d", w.Code)
	}
}

func TestQueueFullHTTP(t *testing.T) {
	s, _ := testStore(t)
	app := newApp(s, &ocrClient{}).routes(8090)
	first := uploadFixture(t, app, "first.pdf", pdfFixture)
	if first.Code != http.StatusSeeOther {
		t.Fatal(first.Code)
	}
	j, err := s.claim(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.finish(t.Context(), j.ID, failed, nil, "retry", true); err != nil {
		t.Fatal(err)
	}
	for i := range queueLimit {
		if got := uploadFixture(t, app, fmt.Sprintf("%d.pdf", i), pdfFixture); got.Code != http.StatusSeeOther {
			t.Fatal(got.Code)
		}
	}
	if got := uploadFixture(t, app, "full.pdf", pdfFixture); got.Code != http.StatusServiceUnavailable {
		t.Errorf("queue full upload: got %d", got.Code)
	}
	if got := browserRequest(app, http.MethodPost, first.Header().Get("Location")+"/retry", nil, nil); got.Code != http.StatusServiceUnavailable {
		t.Errorf("queue full retry: got %d", got.Code)
	}
}

func TestEmbeddedAssets(t *testing.T) {
	s, _ := testStore(t)
	app := newApp(s, &ocrClient{}).routes(8090)
	home := browserRequest(app, http.MethodGet, "/", nil, nil)
	if home.Code != http.StatusOK || !strings.Contains(home.Body.String(), `rel="icon" type="image/png" href="/assets/favicon.png"`) {
		t.Fatalf("home missing favicon: %d", home.Code)
	}
	for _, path := range []string{"/assets/favicon.png", "/favicon.ico"} {
		w := browserRequest(app, http.MethodGet, path, nil, nil)
		if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "image/png" {
			t.Errorf("%s: %d %v", path, w.Code, w.Header())
		}
	}
	for _, path := range []string{"/assets/", "/assets/%2e", "/assets/CLAUDE.md", "/assets/main.go", "/assets/does-not-exist"} {
		if w := browserRequest(app, http.MethodGet, path, nil, nil); w.Code != http.StatusNotFound {
			t.Errorf("%s: got %d", path, w.Code)
		}
	}
}
