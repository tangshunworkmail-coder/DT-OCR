// [INPUT]: 依赖 DT-OCR 的 multipart /parse HTTP 接口。
// [OUTPUT]: 提供文档解析、结果校验和故障分类。
// [POS]: Go 工作台与 Python OCR 服务的协议边界。
// [PROTOCOL]: 变更时更新此头部，然后检查 CLAUDE.md

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"time"
)

const (
	maxInputBytes  = 20 << 20
	maxResultBytes = 32 << 20
	maxPages       = 30
)

type document struct {
	Model     string  `json:"model"`
	Source    string  `json:"source"`
	PageCount int     `json:"page_count"`
	Markdown  string  `json:"markdown"`
	Pages     []page  `json:"pages"`
	Metadata  quality `json:"metadata"`
}

type page struct {
	ID       int     `json:"page_id"`
	Width    int     `json:"width"`
	Height   int     `json:"height"`
	Markdown string  `json:"markdown"`
	Blocks   []block `json:"blocks"`
}

type block struct {
	ID           int         `json:"id"`
	Type         string      `json:"type"`
	Label        string      `json:"label"`
	BBox         []int       `json:"bbox"`
	Polygon      [][]float64 `json:"polygon_px"`
	ReadingOrder *int        `json:"reading_order"`
	Content      string      `json:"content"`
	LayoutScore  *float64    `json:"layout_score"`
	Retries      []string    `json:"retries"`
}

type quality struct {
	BlankPages   []int `json:"blank_pages"`
	EmptyRegions int   `json:"empty_regions"`
}

type parseError struct {
	message string
	retry   bool
}

func (e *parseError) Error() string { return e.message }

type ocrClient struct {
	url  string
	http *http.Client
}

func newOCRClient(base string, timeout time.Duration) (*ocrClient, error) {
	u, err := url.Parse(base)
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") ||
		u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("upstream must be an HTTP(S) base URL without credentials, query, or fragment")
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	return &ocrClient{
		url: u.JoinPath("parse").String(),
		http: &http.Client{
			Transport:     transport,
			Timeout:       timeout,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

func (c *ocrClient) parse(ctx context.Context, name string, input []byte) (document, error) {
	var framing bytes.Buffer
	form := multipart.NewWriter(&framing)
	if _, err := form.CreateFormFile("file", name); err != nil {
		return document{}, err
	}
	split := framing.Len()
	if err := form.Close(); err != nil {
		return document{}, err
	}
	body := io.MultiReader(bytes.NewReader(framing.Bytes()[:split]), bytes.NewReader(input),
		bytes.NewReader(framing.Bytes()[split:]))
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url, body)
	if err != nil {
		return document{}, err
	}
	request.ContentLength = int64(framing.Len() + len(input))
	request.Header.Set("Content-Type", form.FormDataContentType())
	response, err := c.http.Do(request)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return document{}, &parseError{"识别超时，可以稍后重试。", true}
		}
		return document{}, &parseError{"无法连接 DT-OCR，可以稍后重试。", true}
	}
	defer response.Body.Close()

	switch response.StatusCode {
	case http.StatusOK:
	case http.StatusRequestEntityTooLarge:
		return document{}, &parseError{"文件超过 DT-OCR 的上传限制。", false}
	case http.StatusBadRequest, http.StatusUnsupportedMediaType, http.StatusUnprocessableEntity:
		return document{}, &parseError{"DT-OCR 无法读取此文档。请确认文件完整、PDF 未加密，且页数和尺寸符合限制。", false}
	case http.StatusTooManyRequests, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return document{}, &parseError{"DT-OCR 暂时无法转换文档，可以稍后重试。", true}
	default:
		return document{}, &parseError{fmt.Sprintf("DT-OCR 返回 HTTP %d，请检查服务配置。", response.StatusCode), true}
	}

	data, err := io.ReadAll(io.LimitReader(response.Body, maxResultBytes+1))
	if err != nil {
		return document{}, &parseError{"读取识别结果中断，可以稍后重试。", true}
	}
	if len(data) > maxResultBytes {
		return document{}, &parseError{"识别结果超过 32 MiB，请拆分文档。", false}
	}
	var doc document
	if err := json.Unmarshal(data, &doc); err != nil || doc.Model == "" ||
		doc.PageCount != len(doc.Pages) || doc.PageCount < 1 {
		return document{}, &parseError{"DT-OCR 返回了无效的文档结果。", true}
	}
	if doc.PageCount > maxPages {
		return document{}, &parseError{"文档超过 30 页，请拆分后上传。", false}
	}
	for index, p := range doc.Pages {
		if p.ID != index+1 || p.Width <= 0 || p.Height <= 0 {
			return document{}, &parseError{"DT-OCR 返回了无效的页码或尺寸。", true}
		}
	}
	doc.Source = name
	return doc, nil
}
