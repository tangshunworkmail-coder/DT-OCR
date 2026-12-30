// [INPUT]: 依赖本机回环、测试子进程、真实信号和慢 HTTP 请求。
// [OUTPUT]: 验证端口、数据目录锁与退出恢复。
// [POS]: 工作台进程生命周期的回归测试。
// [PROTOCOL]: 变更时更新此头部，然后检查 CLAUDE.md

package main

import (
	"bufio"
	"context"
	"database/sql"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestWorkbenchProcess(t *testing.T) {
	if os.Getenv("DTOCR_TEST_PROCESS") != "1" {
		return
	}
	for i, arg := range os.Args {
		if arg == "--" {
			os.Args = append(os.Args[:1], os.Args[i+1:]...)
			flag.CommandLine = flag.NewFlagSet(os.Args[0], flag.ExitOnError)
			main()
			return
		}
	}
	t.Fatal("missing child process arguments")
}

func TestProcessLifecycle(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires POSIX SIGTERM")
	}
	entered := make(chan struct{})
	client := testOCRClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ready":
			w.WriteHeader(http.StatusServiceUnavailable)
		case "/model/info":
			io.WriteString(w, `{"layout":"document","max_pages":100,"max_upload_mb":32}`)
		case "/parse":
			io.Copy(io.Discard, r.Body)
			close(entered)
			select {
			case <-r.Context().Done():
			case <-t.Context().Done():
			}
		default:
			http.NotFound(w, r)
		}
	})
	dir := t.TempDir()
	database := filepath.Join(dir, "workbench.sqlite3")
	s, err := openStore(t.Context(), database)
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.create(t.Context(), "running.pdf", "application/pdf", []byte(pdfFixture))
	s.db.Close()
	if err != nil {
		t.Fatal(err)
	}

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestWorkbenchProcess$", "--",
		"-port", "0", "-upstream", client.base.String(), "-data", dir)
	cmd.Env = append(os.Environ(), "DTOCR_TEST_PROCESS=1")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	waited := false
	defer func() {
		if !waited {
			cancel()
			cmd.Wait()
		}
	}()
	line := make(chan string, 1)
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		scanner := bufio.NewScanner(stdout)
		for scanner.Scan() {
			if strings.HasPrefix(scanner.Text(), "DT-OCR Workbench: http://") {
				line <- strings.TrimPrefix(scanner.Text(), "DT-OCR Workbench: http://")
			}
		}
	}()
	var addr string
	select {
	case addr = <-line:
	case <-drained:
		t.Fatal("process exited before announcing its port")
	case <-ctx.Done():
		t.Fatal("workbench did not announce its port")
	}
	if strings.HasSuffix(addr, ":0") {
		t.Fatalf("expected an assigned port: %s", addr)
	}
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("worker did not contact upstream /parse")
	}
	if err := run(ctx, 0, client.base.String(), dir, time.Second); err == nil || !strings.Contains(err.Error(), "data directory") {
		t.Fatalf("duplicate data directory: %v", err)
	}

	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp4", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(10 * time.Second))
	if _, err := fmt.Fprintf(conn, "POST /jobs HTTP/1.1\r\nHost: %s\r\nContent-Type: multipart/form-data; boundary=slow\r\nContent-Length: 200\r\nExpect: 100-continue\r\n\r\n", addr); err != nil {
		t.Fatal(err)
	}
	// The interim response confirms the handler is reading the upload body.
	resp, err := http.ReadResponse(bufio.NewReader(conn), &http.Request{Method: http.MethodPost})
	if err != nil || resp.StatusCode != http.StatusContinue {
		t.Fatalf("slow upload did not start: %v, %v", resp, err)
	}
	resp.Body.Close()
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	<-drained
	err = cmd.Wait()
	waited = true
	if err != nil {
		t.Fatalf("SIGTERM should exit successfully with an active upload: %v", err)
	}

	db, err := sql.Open("sqlite", database)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// Inspect the stopped process's state directly without invoking startup recovery.
	j, err := (&store{db: db}).get(t.Context(), id)
	if err != nil || j.State != interrupted || !j.CanRetry {
		t.Fatalf("SIGTERM did not mark the running job interrupted: %+v, %v", j, err)
	}
}

func TestRunPortInUse(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	port := listener.Addr().(*net.TCPAddr).Port
	err = run(t.Context(), port, "http://127.0.0.1:1", t.TempDir(), time.Second)
	if err == nil || !strings.Contains(err.Error(), "listen tcp4") {
		t.Fatalf("occupied port: %v", err)
	}
}
