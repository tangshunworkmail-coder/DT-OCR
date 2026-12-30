// [INPUT]: 依赖 database/sql 和 SQLite 存取任务。
// [OUTPUT]: 提供任务上传、领取、完成、重试和原件读取。
// [POS]: 工作台唯一的持久化边界。
// [PROTOCOL]: 变更时更新此头部，然后检查 CLAUDE.md

package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

type jobState string

const (
	queued      jobState = "queued"
	running     jobState = "running"
	succeeded   jobState = "succeeded"
	failed      jobState = "failed"
	interrupted jobState = "interrupted"
	queueLimit           = 8
)

var errQueueFull = errors.New("queue full")

var stateLabels = map[jobState]string{
	queued: "排队中", running: "识别中", succeeded: "已完成",
	failed: "识别失败", interrupted: "已中断",
}

type job struct {
	ID, Name, MediaType string
	State               jobState
	Created             time.Time
	Failure             string
	CanRetry            bool
}

func (j job) Label() string { return stateLabels[j.State] }
func (j job) Pending() bool { return j.State == queued || j.State == running }

type store struct{ db *sql.DB }

func openStore(ctx context.Context, path string) (*store, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	if err := file.Close(); err != nil {
		return nil, err
	}
	dsn := &url.URL{Scheme: "file", Path: filepath.ToSlash(path)}
	db, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	_, err = db.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS jobs (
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
		CREATE INDEX IF NOT EXISTS jobs_queue ON jobs (state, enqueued);
		UPDATE jobs SET state = 'interrupted', failure = '工作台上次退出，可以重新提交。', can_retry = 1
			WHERE state = 'running';
	`)
	if err != nil {
		db.Close()
		return nil, err
	}
	return &store{db: db}, nil
}

const jobColumns = "id, name, media_type, state, created, failure, can_retry"

func scanJob(row interface{ Scan(...any) error }) (job, error) {
	var j job
	var created int64
	err := row.Scan(&j.ID, &j.Name, &j.MediaType, &j.State, &created, &j.Failure, &j.CanRetry)
	j.Created = time.UnixMilli(created)
	return j, err
}

func (s *store) create(ctx context.Context, name, mediaType string, input []byte) (string, error) {
	var idBytes [16]byte
	rand.Read(idBytes[:])
	id := hex.EncodeToString(idBytes[:])
	result, err := s.db.ExecContext(ctx, `
		INSERT INTO jobs (id, name, media_type, state, created, enqueued, input)
		SELECT ?, ?, ?, 'queued', ?, (SELECT coalesce(max(enqueued), 0) + 1 FROM jobs), ?
		WHERE (SELECT count(*) FROM jobs WHERE state = 'queued') < ?
	`, id, name, mediaType, time.Now().UnixMilli(), input, queueLimit)
	if err != nil {
		return "", err
	}
	count, err := result.RowsAffected()
	if err == nil && count == 0 {
		return "", errQueueFull
	}
	return id, err
}

func (s *store) get(ctx context.Context, id string) (job, error) {
	return scanJob(s.db.QueryRowContext(ctx, "SELECT "+jobColumns+" FROM jobs WHERE id = ?", id))
}

func (s *store) list(ctx context.Context) ([]job, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+jobColumns+" FROM jobs ORDER BY rowid DESC LIMIT 50")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var jobs []job
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return nil, err
		}
		jobs = append(jobs, j)
	}
	return jobs, rows.Err()
}

func (s *store) claim(ctx context.Context) (job, error) {
	return scanJob(s.db.QueryRowContext(ctx, `
		UPDATE jobs SET state = 'running'
		WHERE id = (SELECT id FROM jobs WHERE state = 'queued' ORDER BY enqueued, rowid LIMIT 1)
		RETURNING `+jobColumns))
}

func (s *store) original(ctx context.Context, id string) (job, []byte, error) {
	var j job
	var input []byte
	err := s.db.QueryRowContext(ctx, "SELECT name, media_type, input FROM jobs WHERE id = ?", id).
		Scan(&j.Name, &j.MediaType, &input)
	return j, input, err
}

func (s *store) result(ctx context.Context, id string) ([]byte, error) {
	var result []byte
	err := s.db.QueryRowContext(ctx, "SELECT result FROM jobs WHERE id = ? AND state = 'succeeded'", id).
		Scan(&result)
	return result, err
}

func (s *store) finish(ctx context.Context, id string, state jobState, result []byte, failure string, retry bool) error {
	update, err := s.db.ExecContext(ctx, `
		UPDATE jobs SET state = ?, result = ?, failure = ?, can_retry = ? WHERE id = ? AND state = 'running'
	`, state, result, failure, retry, id)
	if err != nil {
		return err
	}
	count, err := update.RowsAffected()
	if err == nil && count != 1 {
		return fmt.Errorf("job %s is no longer running", id)
	}
	return err
}

func (s *store) retry(ctx context.Context, id string) (bool, error) {
	update, err := s.db.ExecContext(ctx, `
		UPDATE jobs SET state = 'queued', enqueued = (SELECT coalesce(max(enqueued), 0) + 1 FROM jobs),
			failure = '', can_retry = 0
		WHERE id = ? AND state IN ('failed', 'interrupted') AND can_retry = 1
		AND (SELECT count(*) FROM jobs WHERE state = 'queued') < ?
	`, id, queueLimit)
	if err != nil {
		return false, err
	}
	count, err := update.RowsAffected()
	return count == 1, err
}
