// [INPUT]: 依赖运行参数、SQLite、DT-OCR 地址和内嵌页面。
// [OUTPUT]: 提供本地工作台进程及任务 worker 生命周期。
// [POS]: 组装 HTTP、任务和识别客户端。
// [PROTOCOL]: 变更时更新此头部，然后检查 CLAUDE.md

package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"github.com/gofrs/flock"
)

func main() {
	port := flag.Int("port", 8090, "IPv4 loopback port (0 selects an available port)")
	base := flag.String("upstream", "http://127.0.0.1:8080", "DT-OCR HTTP base URL")
	dir := flag.String("data", "output/workbench", "local directory for the SQLite database")
	timeout := flag.Duration("timeout", 15*time.Minute, "maximum duration of one OCR request")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, *port, *base, *dir, *timeout); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, port int, base, dir string, timeout time.Duration) error {
	if timeout <= 0 {
		return errors.New("OCR timeout must be positive")
	}
	client, err := newOCRClient(base, timeout)
	if err != nil {
		return err
	}
	defer client.http.CloseIdleConnections()

	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	lock := flock.New(filepath.Join(dir, "workbench.lock"))
	locked, err := lock.TryLock()
	if err != nil {
		return err
	}
	if !locked {
		return errors.New("another workbench instance is using this data directory")
	}
	defer lock.Close()
	s, err := openStore(ctx, filepath.Join(dir, "workbench.sqlite3"))
	if err != nil {
		return err
	}
	defer s.db.Close()

	listener, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		return err
	}
	defer listener.Close()
	actualPort := listener.Addr().(*net.TCPAddr).Port
	app := newApp(s)
	server := &http.Server{
		Handler:           app.routes(actualPort),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       60 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	workerCtx, stopWorker := context.WithCancel(ctx)
	workerDone := make(chan struct{})
	go func() {
		defer close(workerDone)
		runWorker(workerCtx, s, client)
	}()

	serverDone := make(chan error, 1)
	go func() { serverDone <- server.Serve(listener) }()
	fmt.Printf("DT-OCR Workbench: http://%s\n", listener.Addr())
	select {
	case err = <-serverDone:
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		err = server.Shutdown(shutdown)
		cancel()
		if err != nil {
			server.Close()
		}
	}
	stopWorker()
	<-workerDone
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func runWorker(ctx context.Context, s *store, client *ocrClient) {
	poll := time.NewTicker(time.Second)
	defer poll.Stop()
	for ctx.Err() == nil {
		j, err := s.claim(ctx)
		if err == nil {
			runJob(ctx, s, client, j)
			continue
		}
		if ctx.Err() != nil {
			return
		}
		if !errors.Is(err, sql.ErrNoRows) {
			log.Printf("claim OCR job: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-poll.C:
		}
	}
}

func runJob(ctx context.Context, s *store, client *ocrClient, j job) {
	var result []byte
	_, input, err := s.original(ctx, j.ID)
	if err == nil {
		var doc document
		doc, err = client.parse(ctx, j.Name, input)
		if err == nil && j.MediaType != "application/pdf" && doc.PageCount != 1 {
			err = &parseError{"请将多帧图片拆分为单页图片后上传。", false}
		}
		if err == nil {
			result, err = json.Marshal(doc)
		}
	}

	state, message, canRetry := succeeded, "", false
	if err != nil {
		var upstream *parseError
		switch {
		case ctx.Err() != nil:
			state, message, canRetry = interrupted, "工作台已退出，可以重新提交。", true
		case errors.As(err, &upstream):
			state, message, canRetry = failed, upstream.message, upstream.retry
		default:
			log.Printf("OCR job %s: %v", j.ID, err)
			state, message, canRetry = failed, "工作台未能保存结果，可以重新提交。", true
		}
		result = nil
	}

	for {
		saveCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		err := s.finish(saveCtx, j.ID, state, result, message, canRetry)
		cancel()
		if err == nil {
			return
		}
		log.Printf("store OCR job %s: %v", j.ID, err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
	}
}
