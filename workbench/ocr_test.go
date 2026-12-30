// [INPUT]: 依赖模拟 DT-OCR HTTP 服务和文档样本。
// [OUTPUT]: 验证上游探测、限制协商与失败分类。
// [POS]: 工作台与识别服务的契约回归测试。
// [PROTOCOL]: 变更时更新此头部，然后检查 CLAUDE.md

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func testOCRClient(t *testing.T, handler http.HandlerFunc) *ocrClient {
	t.Helper()
	backend := httptest.NewServer(handler)
	t.Cleanup(backend.Close)
	client, err := newOCRClient(backend.URL, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.http.CloseIdleConnections)
	return client
}

func requireParseError(t *testing.T, err error, retry bool, message string) {
	t.Helper()
	var got *parseError
	if !errors.As(err, &got) || got.retry != retry || !strings.Contains(got.message, message) {
		t.Fatalf("got %#v, want retry=%t and message containing %q", err, retry, message)
	}
}

func TestParseHTTPStatuses(t *testing.T) {
	for _, test := range []struct {
		status  int
		retry   bool
		message string
	}{
		{301, false, "HTTP 301"}, {307, false, "HTTP 307"}, {400, false, "无法读取"},
		{401, false, "HTTP 401"}, {403, false, "HTTP 403"}, {404, false, "HTTP 404"},
		{405, false, "HTTP 405"}, {413, false, "上传限制"}, {415, false, "无法读取"},
		{422, false, "无法读取"}, {429, true, "稍后重试"}, {500, true, "检查服务配置"},
		{501, true, "检查服务配置"}, {502, true, "稍后重试"},
		{503, false, "DTOCR_LAYOUT_MODEL"}, {504, true, "稍后重试"},
	} {
		t.Run(fmt.Sprint(test.status), func(t *testing.T) {
			client := testOCRClient(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Location", "/unexpected")
				if r.URL.Path != "/parse" {
					t.Error("followed an upstream redirect")
				}
				w.WriteHeader(test.status)
			})
			_, err := client.parse(t.Context(), "test.pdf", []byte(pdfFixture))
			requireParseError(t, err, test.retry, test.message)
		})
	}
}

func TestParseTransportFailures(t *testing.T) {
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	client, err := newOCRClient(closed.URL, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.parse(t.Context(), "test.pdf", []byte(pdfFixture))
	requireParseError(t, err, true, "无法连接")

	client = testOCRClient(t, func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		<-r.Context().Done()
	})
	client.http.Timeout = 100 * time.Millisecond
	_, err = client.parse(t.Context(), "test.pdf", []byte(pdfFixture))
	requireParseError(t, err, true, "识别超时")
}

func validDocument(pages int) document {
	doc := document{Model: "dtocr", PageCount: pages, Pages: make([]page, pages)}
	for i := range doc.Pages {
		doc.Pages[i] = page{ID: i + 1, Width: 200, Height: 300}
	}
	return doc
}

func TestParseResultValidation(t *testing.T) {
	for _, test := range []struct {
		name    string
		doc     document
		write   func(io.Writer)
		retry   bool
		message string
	}{
		{name: "non-JSON", write: func(w io.Writer) { io.WriteString(w, "not JSON") }, retry: true, message: "无效的文档"},
		{name: "page count mismatch", doc: document{Model: "dtocr", PageCount: 2, Pages: validDocument(1).Pages}, retry: true, message: "无效的文档"},
		{name: "invalid page ID", doc: document{Model: "dtocr", PageCount: 1, Pages: []page{{ID: 2, Width: 1, Height: 1}}}, retry: true, message: "无效的页码"},
		{name: "zero width", doc: document{Model: "dtocr", PageCount: 1, Pages: []page{{ID: 1, Height: 1}}}, retry: true, message: "无效的页码"},
		{name: "negative height", doc: document{Model: "dtocr", PageCount: 1, Pages: []page{{ID: 1, Width: 1, Height: -1}}}, retry: true, message: "无效的页码"},
		{name: "too many pages", doc: validDocument(maxPages + 1), message: "超过 30 页"},
		{name: "oversize result", write: func(w io.Writer) {
			chunk := bytes.Repeat([]byte("x"), mebibyte)
			for range maxResultBytes / mebibyte {
				w.Write(chunk)
			}
			w.Write(chunk[:1])
		}, message: "超过 32 MiB"},
	} {
		t.Run(test.name, func(t *testing.T) {
			client := testOCRClient(t, func(w http.ResponseWriter, r *http.Request) {
				if test.write != nil {
					test.write(w)
				} else {
					json.NewEncoder(w).Encode(test.doc)
				}
			})
			_, err := client.parse(t.Context(), "test.pdf", []byte(pdfFixture))
			requireParseError(t, err, test.retry, test.message)
		})
	}
}

func TestMultiFrameImageFailure(t *testing.T) {
	s, _ := testStore(t)
	client := testOCRClient(t, func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(validDocument(2))
	})
	id, err := s.create(t.Context(), "image.png", "image/png", []byte("\x89PNG\r\n\x1a\n"))
	if err != nil {
		t.Fatal(err)
	}
	j, err := s.claim(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	runJob(t.Context(), s, client, j)
	j, err = s.get(t.Context(), id)
	if err != nil || j.State != failed || j.CanRetry || !strings.Contains(j.Failure, "多帧图片") {
		t.Fatalf("image job: %+v, %v", j, err)
	}
}

func TestUpstreamProbe(t *testing.T) {
	for _, test := range []struct {
		name, readiness, info, message string
		readyCode                      int
		upload, pages                  int
	}{
		{"upstream defaults", `{"status":"ready","document":true}`, `{"layout":"document","max_pages":100,"max_upload_mb":32}`, "已就绪", 200, 32, 100},
		{"stricter upstream", `{"status":"ready","document":true}`, `{"layout":"document","max_pages":5,"max_upload_mb":1}`, "已就绪", 200, 1, 5},
		{"upload safety cap", `{"status":"ready","document":true}`, `{"layout":"document","max_pages":100,"max_upload_mb":128}`, "已就绪", 200, 32, 100},
		{"no layout", `{"status":"ready","document":false}`, `{"layout":null,"max_pages":100,"max_upload_mb":32}`, "DTOCR_LAYOUT_MODEL", 200, 32, 100},
		{"info only", "", `{"layout":"document","max_pages":40,"max_upload_mb":3}`, "未就绪", 503, 3, 40},
		{"ready only", `{"status":"ready","document":true}`, `{"layout":"document","max_pages":0,"max_upload_mb":64}`, "默认限制", 200, 20, 30},
		{"bad responses", "invalid", "invalid", "未就绪", 200, 20, 30},
	} {
		t.Run(test.name, func(t *testing.T) {
			client := testOCRClient(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/ocr/ready":
					w.WriteHeader(test.readyCode)
					io.WriteString(w, test.readiness)
				case "/ocr/model/info":
					io.WriteString(w, test.info)
				case "/ocr/parse":
					json.NewEncoder(w).Encode(validDocument(31))
				default:
					http.NotFound(w, r)
				}
			})
			client.base = client.base.JoinPath("ocr")
			client.probe(t.Context())
			status := client.upstreamStatus()
			if status.UploadMiB != test.upload || status.MaxPages != test.pages || !strings.Contains(status.Message, test.message) {
				t.Fatalf("unexpected status: %+v", status)
			}
			s, _ := testStore(t)
			app := newApp(s, client).routes(8090)
			home := browserRequest(app, http.MethodGet, "/", nil, nil)
			if !strings.Contains(home.Body.String(), test.message) ||
				!strings.Contains(home.Body.String(), fmt.Sprintf("最大 %d MiB · 最多 %d 页", test.upload, test.pages)) {
				t.Errorf("configured limits/status missing from home: %d", home.Code)
			}
			if test.upload == 1 {
				w := uploadFixture(t, app, "oversize.pdf", pdfFixture+strings.Repeat("x", mebibyte))
				if w.Code != http.StatusRequestEntityTooLarge || !strings.Contains(w.Body.String(), "超过 1 MiB") {
					t.Errorf("lower upload cap: %d", w.Code)
				}
			}
			_, err := client.parse(t.Context(), "test.pdf", []byte(pdfFixture))
			if test.pages < 31 {
				requireParseError(t, err, false, fmt.Sprintf("超过 %d 页", test.pages))
			} else if err != nil {
				t.Fatalf("31-page result with limit %d: %v", test.pages, err)
			}
		})
	}
}
