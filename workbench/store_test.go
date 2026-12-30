// [INPUT]: 依赖旧版 SQLite 数据、临时数据库和模拟 OCR 服务。
// [OUTPUT]: 验证数据库迁移、BLOB 隔离及任务写入故障恢复。
// [POS]: 工作台持久化边界的回归测试。
// [PROTOCOL]: 变更时更新此头部，然后检查 CLAUDE.md

package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"testing"
	"time"
)

func TestLegacyStoreMigration(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "legacy.sqlite3")
	legacy, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer legacy.Close()
	if _, err := legacy.ExecContext(ctx, `
		CREATE TABLE jobs (
			id TEXT NOT NULL PRIMARY KEY,
			name TEXT NOT NULL,
			media_type TEXT NOT NULL,
			state TEXT NOT NULL CHECK (state IN ('queued', 'running', 'succeeded', 'failed', 'interrupted')),
			created INTEGER NOT NULL,
			enqueued INTEGER NOT NULL,
			input BLOB NOT NULL,
			result BLOB,
			failure TEXT NOT NULL DEFAULT '',
			can_retry INTEGER NOT NULL DEFAULT 0,
			CHECK ((state = 'succeeded') = (result IS NOT NULL))
		);
		CREATE INDEX jobs_queue ON jobs (state, enqueued);
		INSERT INTO jobs VALUES ('done', 'done.pdf', 'application/pdf', 'succeeded', 1, 1, zeroblob(20971520), x'7B7D', '', 0);
		INSERT INTO jobs VALUES ('first', 'a.pdf', 'application/pdf', 'queued', 2, 4, x'01', NULL, '', 0);
		INSERT INTO jobs VALUES ('second', 'b.pdf', 'application/pdf', 'queued', 3, 4, x'02', NULL, '', 0);
		INSERT INTO jobs VALUES ('active', 'c.pdf', 'application/pdf', 'running', 4, 3, x'03', NULL, '', 0);
		INSERT INTO jobs VALUES ('failed', 'd.pdf', 'application/pdf', 'failed', 5, 5, x'04', NULL, 'retryable', 1);
	`); err != nil {
		t.Fatal(err)
	}
	if err := legacy.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := openStore(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.db.Close()

	var metadataBlobs int
	if err := s.db.QueryRowContext(ctx, `
		SELECT count(*) FROM pragma_table_info('jobs') WHERE upper(type) = 'BLOB'
	`).Scan(&metadataBlobs); err != nil || metadataBlobs != 0 {
		t.Fatalf("metadata BLOB count %d: %v", metadataBlobs, err)
	}
	jobs, err := s.list(ctx)
	if err != nil || len(jobs) != 5 {
		t.Fatalf("migrated jobs: %+v, %v", jobs, err)
	}
	for i, id := range []string{"failed", "active", "second", "first", "done"} {
		if jobs[i].ID != id {
			t.Errorf("list order at %d: %s, want %s", i, jobs[i].ID, id)
		}
	}
	if jobs[0].Failure != "retryable" || !jobs[0].CanRetry || jobs[1].State != interrupted || !jobs[1].CanRetry {
		t.Fatalf("migration lost job state: %+v", jobs)
	}
	result, err := s.result(ctx, "done")
	if err != nil || string(result) != "{}" {
		t.Fatalf("result: %q, %v", result, err)
	}
	_, original, err := s.original(ctx, "done")
	if err != nil || !bytes.Equal(original, make([]byte, (fallbackUploadMiB*mebibyte))) {
		t.Fatalf("migrated original: got %d bytes, %v", len(original), err)
	}
	for _, id := range []string{"first", "second"} {
		j, err := s.claim(ctx)
		if err != nil || j.ID != id {
			t.Fatalf("claim order: %+v, %v, want %s", j, err, id)
		}
	}
}

func TestWorkerContinuesAfterPersistentFinishError(t *testing.T) {
	s, path := testStore(t)
	client := testOCRClient(t, func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(validDocument(1))
	})
	for _, name := range []string{"broken.pdf", "healthy.pdf"} {
		if _, err := s.create(t.Context(), name, "application/pdf", []byte(pdfFixture)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.db.ExecContext(t.Context(), `
		CREATE TRIGGER reject_finish BEFORE UPDATE OF state ON jobs
		WHEN OLD.name = 'broken.pdf' AND NEW.state = 'succeeded'
		BEGIN SELECT RAISE(ABORT, 'injected persistent failure'); END;
	`); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		runWorker(ctx, s, client)
	}()
	defer func() {
		cancel()
		<-done
	}()

	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	var jobs []job
	for {
		var err error
		jobs, err = s.list(ctx)
		if err != nil {
			t.Fatalf("waiting for the second job: %v", err)
		}
		if len(jobs) == 2 && jobs[0].State == succeeded {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatalf("worker stalled: %+v", jobs)
		case <-ticker.C:
		}
	}
	if jobs[1].State != running {
		t.Fatalf("failed write changed job state: %+v", jobs[1])
	}
	if _, err := s.result(ctx, jobs[1].ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("failed write left a result: %v", err)
	}
	if err := s.finish(ctx, jobs[0].ID, failed, nil, "late write", true); !errors.Is(err, errJobNotRunning) {
		t.Fatalf("late completion: %v", err)
	}
	cancel()
	<-done
	if err := s.db.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := openStore(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.db.Close()
	recovered, err := reopened.get(t.Context(), jobs[1].ID)
	if err != nil || recovered.State != interrupted || !recovered.CanRetry {
		t.Fatalf("failed-write job not recovered: %+v, %v", recovered, err)
	}
}
