// [INPUT]: 依赖任务存储、上游限制、DT-OCR 文档结构和内嵌界面。
// [OUTPUT]: 提供上传、状态、逐页预览、原件和导出的 HTTP 路由。
// [POS]: 本地浏览器与工作台之间的入口。
// [PROTOCOL]: 变更时更新此头部，然后检查 CLAUDE.md

package main

import (
	"bytes"
	"database/sql"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"log"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/microcosm-cc/bluemonday"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/renderer/html"
)

//go:embed index.html assets/*.css assets/*.js assets/favicon.png
var webFiles embed.FS

var views = template.Must(template.ParseFS(webFiles, "index.html"))

var markdown = goldmark.New(goldmark.WithExtensions(extension.Table, extension.Strikethrough),
	goldmark.WithRendererOptions(html.WithUnsafe()))

var previewPolicy = func() *bluemonday.Policy {
	policy := bluemonday.NewPolicy()
	policy.AllowElements("h1", "h2", "h3", "h4", "h5", "h6", "p", "strong", "em", "del", "s",
		"ul", "ol", "li", "br", "hr", "blockquote", "pre", "code",
		"table", "thead", "tbody", "tfoot", "tr", "th", "td", "caption", "colgroup", "col")
	policy.AllowAttrs("rowspan", "colspan").Matching(bluemonday.Integer).OnElements("td", "th")
	return policy
}()

type app struct {
	store   *store
	client  *ocrClient
	uploads chan struct{}
}

type viewData struct {
	Upstream       upstreamStatus
	Jobs           []job
	Job            *job
	Document       *document
	Page           *page
	Preview        template.HTML
	Error          string
	Previous, Next int
	EmptyPage      bool
}

func newApp(s *store, client *ocrClient) *app {
	return &app{store: s, client: client, uploads: make(chan struct{}, 2)}
}

func (a *app) routes(port int) http.Handler {
	mux := http.NewServeMux()
	assets, err := fs.Sub(webFiles, "assets")
	if err != nil {
		panic(err)
	}
	mux.HandleFunc("GET /assets/{file}", func(w http.ResponseWriter, r *http.Request) {
		file := r.PathValue("file")
		info, err := fs.Stat(assets, file)
		if err != nil || !info.Mode().IsRegular() {
			http.NotFound(w, r)
			return
		}
		http.ServeFileFS(w, r, assets, file)
	})
	mux.HandleFunc("GET /favicon.ico", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFileFS(w, r, assets, "favicon.png")
	})
	mux.HandleFunc("GET /{$}", a.home)
	mux.HandleFunc("POST /jobs", a.upload)
	mux.HandleFunc("GET /jobs/{id}", a.detail)
	mux.HandleFunc("GET /jobs/{id}/status", a.status)
	mux.HandleFunc("POST /jobs/{id}/retry", a.retry)
	mux.HandleFunc("GET /jobs/{id}/original", a.original)
	mux.HandleFunc("GET /jobs/{id}/download/{format}", a.download)
	protected := http.NewCrossOriginProtection().Handler(mux)
	host, localhost := fmt.Sprintf("127.0.0.1:%d", port), fmt.Sprintf("localhost:%d", port)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != host && r.Host != localhost {
			http.Error(w, "Invalid host", http.StatusMisdirectedRequest)
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'self'; form-action 'self'")
		protected.ServeHTTP(w, r)
	})
}

func render(w http.ResponseWriter, code int, data viewData) {
	var body bytes.Buffer
	if err := views.ExecuteTemplate(&body, "index.html", data); err != nil {
		serverError(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(code)
	body.WriteTo(w)
}

func serverError(w http.ResponseWriter, err error) {
	if errors.Is(err, sql.ErrNoRows) {
		render(w, http.StatusNotFound, viewData{Error: "找不到这个文档。"})
		return
	}
	log.Printf("workbench: %v", err)
	http.Error(w, "工作台暂时无法读取数据。", http.StatusInternalServerError)
}

func (a *app) home(w http.ResponseWriter, r *http.Request) {
	jobs, err := a.store.list(r.Context())
	if err != nil {
		serverError(w, err)
		return
	}
	render(w, http.StatusOK, viewData{Jobs: jobs, Upstream: a.client.upstreamStatus()})
}

var fileTypes = map[string]string{
	".pdf": "application/pdf", ".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg",
}

func (a *app) upload(w http.ResponseWriter, r *http.Request) {
	select {
	case a.uploads <- struct{}{}:
		defer func() { <-a.uploads }()
	default:
		render(w, http.StatusServiceUnavailable, viewData{Error: "此刻上传较多，请稍后再试。"})
		return
	}

	limits := a.client.upstreamStatus()
	maxBytes := limits.uploadBytes()
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes+(64<<10))
	reader, err := r.MultipartReader()
	if err != nil {
		render(w, http.StatusBadRequest, viewData{Error: "请选择一个 PDF、PNG 或 JPEG 文件。"})
		return
	}
	part, err := reader.NextPart()
	if err != nil {
		uploadError(w, err)
		return
	}
	name := path.Base(strings.ReplaceAll(part.FileName(), "\\", "/"))
	if part.FormName() != "file" || part.FileName() == "" || len(name) > 255 ||
		strings.IndexFunc(name, func(r rune) bool { return r < 32 || r == 127 }) >= 0 {
		render(w, http.StatusBadRequest, viewData{Error: "请选择一个文件，文件名最长为 255 字节。"})
		return
	}
	mediaType := fileTypes[strings.ToLower(path.Ext(name))]
	if mediaType == "" {
		render(w, http.StatusUnsupportedMediaType, viewData{Error: "请上传 PDF、PNG 或 JPEG。"})
		return
	}
	input, err := io.ReadAll(io.LimitReader(part, maxBytes+1))
	if err != nil {
		uploadError(w, err)
		return
	}
	if int64(len(input)) > maxBytes {
		render(w, http.StatusRequestEntityTooLarge, viewData{Error: limits.uploadLimitMessage()})
		return
	}
	if _, err := reader.NextPart(); err != io.EOF {
		uploadError(w, err)
		return
	}
	matchesType := http.DetectContentType(input) == mediaType
	if mediaType == "application/pdf" {
		const pdfHeaderWindow = 1024
		matchesType = bytes.Contains(input[:min(len(input), pdfHeaderWindow)], []byte("%PDF-"))
	}
	if !matchesType {
		render(w, http.StatusUnsupportedMediaType, viewData{Error: "文件内容与扩展名不一致，或文件为空。"})
		return
	}
	id, err := a.store.create(r.Context(), name, mediaType, input)
	if errors.Is(err, errQueueFull) {
		render(w, http.StatusServiceUnavailable, viewData{Error: "识别队列已满，请稍后上传。"})
		return
	}
	if err != nil {
		serverError(w, err)
		return
	}
	http.Redirect(w, r, "/jobs/"+id, http.StatusSeeOther)
}

func uploadError(w http.ResponseWriter, err error) {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		render(w, http.StatusRequestEntityTooLarge, viewData{Error: "上传请求超过大小限制。"})
		return
	}
	render(w, http.StatusBadRequest, viewData{Error: "上传不完整。请重新选择一个文件。"})
}

func (a *app) detail(w http.ResponseWriter, r *http.Request) {
	j, err := a.store.get(r.Context(), r.PathValue("id"))
	if err != nil {
		serverError(w, err)
		return
	}
	data := viewData{Job: &j}
	if j.State == succeeded {
		doc, err := a.readDocument(r, j.ID)
		if err != nil {
			serverError(w, err)
			return
		}
		number := 1
		if value := r.URL.Query().Get("page"); value != "" {
			number, err = strconv.Atoi(value)
		}
		if err != nil || number < 1 || number > doc.PageCount {
			render(w, http.StatusNotFound, viewData{Error: "找不到这一页。"})
			return
		}
		p := &doc.Pages[number-1]
		var htmlBody bytes.Buffer
		if err := markdown.Convert([]byte(p.Markdown), &htmlBody); err != nil {
			serverError(w, err)
			return
		}
		data.Document, data.Page = &doc, p
		data.Preview = template.HTML(previewPolicy.SanitizeBytes(htmlBody.Bytes()))
		data.EmptyPage = strings.TrimSpace(p.Markdown) == ""
		data.Previous = number - 1
		if number < doc.PageCount {
			data.Next = number + 1
		}
	}
	render(w, http.StatusOK, data)
}

func (a *app) status(w http.ResponseWriter, r *http.Request) {
	j, err := a.store.get(r.Context(), r.PathValue("id"))
	if err != nil {
		serverError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(j.State)
}

func (a *app) retry(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	j, err := a.store.get(r.Context(), id)
	if err != nil {
		serverError(w, err)
		return
	}
	if j.CanRetry {
		updated, err := a.store.retry(r.Context(), id)
		if err != nil {
			serverError(w, err)
			return
		}
		if !updated {
			j, err = a.store.get(r.Context(), id)
			if err != nil {
				serverError(w, err)
				return
			}
			if j.CanRetry {
				render(w, http.StatusServiceUnavailable, viewData{Job: &j, Error: "识别队列已满，请稍后重试。"})
				return
			}
		}
	}
	http.Redirect(w, r, "/jobs/"+id, http.StatusSeeOther)
}

func (a *app) original(w http.ResponseWriter, r *http.Request) {
	j, input, err := a.store.original(r.Context(), r.PathValue("id"))
	if err != nil {
		serverError(w, err)
		return
	}
	w.Header().Set("Content-Type", j.MediaType)
	w.Header().Set("Content-Disposition", mime.FormatMediaType("inline", map[string]string{"filename": j.Name}))
	http.ServeContent(w, r, j.Name, time.Time{}, bytes.NewReader(input))
}

func (a *app) readDocument(r *http.Request, id string) (document, error) {
	data, err := a.store.result(r.Context(), id)
	if err != nil {
		return document{}, err
	}
	var doc document
	err = json.Unmarshal(data, &doc)
	return doc, err
}

func (a *app) download(w http.ResponseWriter, r *http.Request) {
	format := r.PathValue("format")
	if format != "md" && format != "json" {
		serverError(w, sql.ErrNoRows)
		return
	}
	doc, err := a.readDocument(r, r.PathValue("id"))
	if err != nil {
		serverError(w, err)
		return
	}
	name := strings.TrimSuffix(doc.Source, path.Ext(doc.Source)) + "." + format
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	if format == "md" {
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		io.WriteString(w, doc.Markdown)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	encoder := json.NewEncoder(w)
	encoder.SetIndent("", "  ")
	encoder.Encode(doc)
}
