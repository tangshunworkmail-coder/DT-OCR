// [INPUT]: 依赖 DT-OCR 的 multipart /parse 接口及上游限制。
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
	"sync/atomic"
	"time"
)

const (
	mebibyte          = 1 << 20
	fallbackUploadMiB = 20
	maxUploadMiB      = 32
	maxResultBytes    = 32 * mebibyte
	maxPages          = 30
)

type document struct {
	Model     string           `json:"model"`
	Source    string           `json:"source"`
	PageCount int              `json:"page_count"`
	Markdown  string           `json:"markdown"`
	Pages     []page           `json:"pages"`
	Metadata  documentMetadata `json:"metadata"`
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

type documentMetadata struct {
	BlankPages         []int                 `json:"blank_pages"`
	EmptyRegions       int                   `json:"empty_regions"`
	Version            string                `json:"version,omitempty"`
	Task               string                `json:"task,omitempty"`
	Model              string                `json:"model,omitempty"`
	RecognitionBackend string                `json:"recognition_backend,omitempty"`
	DPI                int                   `json:"dpi,omitempty"`
	PageRules          *bool                 `json:"page_rules,omitempty"`
	SourceSize         int64                 `json:"source_size,omitempty"`
	Generation         *generationParameters `json:"generation,omitempty"`
}

type generationParameters struct {
	Temperature           float64 `json:"temperature"`
	TopP                  float64 `json:"top_p"`
	PresencePenalty       float64 `json:"presence_penalty"`
	RepetitionPenalty     float64 `json:"repetition_penalty"`
	MaxTokens             int     `json:"max_tokens"`
	RequestTimeout        int     `json:"request_timeout"`
	RetryPresencePenalty  float64 `json:"retry_presence_penalty"`
	RetrySameCharacterRun int     `json:"retry_same_character_run"`
	RetryMinRepeats       int     `json:"retry_min_repeats"`
	RetryMinRepeatedChars int     `json:"retry_min_repeated_chars"`
	RetryMinRatio         float64 `json:"retry_min_ratio"`
	RetryMaxUnitChars     int     `json:"retry_max_unit_chars"`
}

type parseError struct {
	message string
	retry   bool
}

func (e *parseError) Error() string { return e.message }

type ocrClient struct {
	base   *url.URL
	http   *http.Client
	status atomic.Pointer[upstreamStatus]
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
		base: u,
		http: &http.Client{
			Transport:     transport,
			Timeout:       timeout,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

func (c *ocrClient) parse(ctx context.Context, name string, input []byte) (document, error) {
	limits := c.upstreamStatus()
	if int64(len(input)) > limits.uploadBytes() {
		return document{}, &parseError{limits.uploadLimitMessage(), false}
	}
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
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base.JoinPath("parse").String(), body)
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

	if err := parseStatusError(response.StatusCode); err != nil {
		return document{}, err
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
	if doc.PageCount > limits.MaxPages {
		return document{}, &parseError{fmt.Sprintf("文档超过 %d 页，请拆分后上传。", limits.MaxPages), false}
	}
	for index, p := range doc.Pages {
		if p.ID != index+1 || p.Width <= 0 || p.Height <= 0 {
			return document{}, &parseError{"DT-OCR 返回了无效的页码或尺寸。", true}
		}
	}
	doc.Source = name
	return doc, nil
}

const layoutMissing = "DT-OCR 未配置文档版面模型。请设置 DTOCR_LAYOUT_MODEL 并重启识别服务。"

func parseStatusError(status int) *parseError {
	switch status {
	case http.StatusOK:
		return nil
	case http.StatusRequestEntityTooLarge:
		return &parseError{"文件超过 DT-OCR 的上传限制。", false}
	case http.StatusBadRequest, http.StatusUnsupportedMediaType, http.StatusUnprocessableEntity:
		return &parseError{"DT-OCR 无法读取此文档。请确认文件完整、PDF 未加密，且页数和尺寸符合限制。", false}
	case http.StatusServiceUnavailable:
		return &parseError{layoutMissing, false}
	case http.StatusTooManyRequests, http.StatusBadGateway, http.StatusGatewayTimeout:
		return &parseError{"DT-OCR 暂时无法转换文档，可以稍后重试。", true}
	default:
		return &parseError{fmt.Sprintf("DT-OCR 返回 HTTP %d，请检查服务配置。", status), status >= 500 && status < 600}
	}
}
