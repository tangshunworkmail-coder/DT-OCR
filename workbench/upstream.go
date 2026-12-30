// [INPUT]: 依赖 DT-OCR 的 /ready、/model/info 与工作台上传上限。
// [OUTPUT]: 提供启动探测结果、界面状态与上传和页数限制。
// [POS]: 在 OCR 客户端与工作台页面之间共享启动配置。
// [PROTOCOL]: 变更时更新此头部，然后检查 CLAUDE.md

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"sync"
	"time"
)

const (
	probeTimeout  = 3 * time.Second
	maxProbeBytes = 64 << 10
)

type upstreamStatus struct {
	UploadMiB int
	MaxPages  int
	Message   string
}

func (s upstreamStatus) uploadBytes() int64 { return int64(s.UploadMiB) * mebibyte }

func (s upstreamStatus) uploadLimitMessage() string {
	return fmt.Sprintf("文件超过 %d MiB，请拆分或压缩。", s.UploadMiB)
}

func (c *ocrClient) upstreamStatus() upstreamStatus {
	if status := c.status.Load(); status != nil {
		return *status
	}
	return upstreamStatus{fallbackUploadMiB, maxPages, "正在检查 DT-OCR 服务。"}
}

func (c *ocrClient) probe(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()

	var ready struct {
		Status   string `json:"status"`
		Document *bool  `json:"document"`
	}
	var info struct {
		Layout       json.RawMessage `json:"layout"`
		MaxPages     int             `json:"max_pages"`
		MaxUploadMiB int             `json:"max_upload_mb"`
	}
	var readyErr, infoErr error
	var probes sync.WaitGroup
	probes.Go(func() {
		readyErr = c.probeEndpoint(ctx, "ready", &ready)
		if readyErr == nil && (ready.Status != "ready" || ready.Document == nil) {
			readyErr = errors.New("invalid readiness response")
		}
	})
	probes.Go(func() {
		infoErr = c.probeEndpoint(ctx, "model/info", &info)
		if infoErr == nil && (info.MaxPages < 1 || info.MaxUploadMiB < 1 ||
			(string(info.Layout) != "null" && string(info.Layout) != `"document"`)) {
			infoErr = errors.New("invalid model information")
		}
	})
	probes.Wait()

	status := c.upstreamStatus()
	if readyErr != nil {
		log.Printf("probe DT-OCR /ready: %v", readyErr)
	}
	if infoErr != nil {
		log.Printf("probe DT-OCR /model/info: %v", infoErr)
	} else {
		status.UploadMiB = min(info.MaxUploadMiB, maxUploadMiB)
		status.MaxPages = info.MaxPages
	}
	switch {
	case (infoErr == nil && string(info.Layout) == "null") || (readyErr == nil && !*ready.Document):
		status.Message = layoutMissing
	case readyErr != nil:
		status.Message = "启动时 DT-OCR 服务未就绪，请检查识别服务。"
	case infoErr != nil:
		status.Message = "DT-OCR 文档识别已就绪。未能读取服务限制，暂用工作台默认限制。"
	default:
		status.Message = "DT-OCR 文档识别在工作台启动时已就绪。"
	}
	c.status.Store(&status)
}

func (c *ocrClient) probeEndpoint(ctx context.Context, endpoint string, target any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base.JoinPath(endpoint).String(), nil)
	if err != nil {
		return err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxProbeBytes+1))
	if err != nil {
		return err
	}
	if len(data) > maxProbeBytes {
		return errors.New("response exceeds probe size limit")
	}
	if err := json.Unmarshal(data, target); err != nil {
		return errors.New("invalid JSON response")
	}
	return nil
}
