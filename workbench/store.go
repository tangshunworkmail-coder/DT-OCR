// [INPUT]: 依赖 database/sql 和 SQLite 存取任务。
// [OUTPUT]: 提供任务状态迁移、原件与识别结果的独立存取。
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

var (
	errQueueFull     = errors.New("queue full")
	errJobNotRunning = errors.New("job is no longer running")
)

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
	dsn := &url.URL{Scheme: "file", Path: filepath.ToSlash(path), RawQuery: "_pragma=foreign_keys(1)"}
	db, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	err = prepareStore(ctx, db)
	if err != nil {
		db.Close()
		return nil, err
	}
	return &store{db: db}, nil
}

const storeSchemaVersion = 1

const storeSchema = `
	CREATE TABLE jobs (
		id TEXT NOT NULL PRIMARY KEY,
		name TEXT NOT NULL,
		media_type TEXT NOT NULL,
		state TEXT NOT NULL CHECK (state IN ('queued', 'running', 'succeeded', 'failed', 'interrupted')),
		created INTEGER NOT NULL,
		enqueued INTEGER NOT NULL,
		failure TEXT NOT NULL DEFAULT '',
		can_retry INTEGER NOT NULL DEFAULT 0
	);
	CREATE INDEX jobs_queue ON jobs (state, enqueued);
	CREATE TABLE job_inputs (
		job_id TEXT NOT NULL PRIMARY KEY REFERENCES jobs (id),
		input BLOB NOT NULL
	);
	CREATE TABLE job_results (
		job_id TEXT NOT NULL PRIMARY KEY REFERENCES jobs (id),
		result BLOB NOT NULL
	);
`

func prepareStore(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var version int
	if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	switch version {
	case 0:
		if err := migrateStore(ctx, tx); err != nil {
			return fmt.Errorf("migrate workbench database: %w", err)
		}
	case storeSchemaVersion:
	default:
		return fmt.Errorf("unsupported workbench database version %d", version)
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE jobs SET state = 'interrupted', failure = '工作台上次退出，可以重新提交。', can_retry = 1
		WHERE state = 'running'
	`); err != nil {
		return err
	}
	return tx.Commit()
}

func migrateStore(ctx context.Context, tx *sql.Tx) error {
	var legacy bool
	if err := tx.QueryRowContext(ctx, `
		SELECT EXISTS (SELECT 1 FROM sqlite_schema WHERE type = 'table' AND name = 'jobs')
	`).Scan(&legacy); err != nil {
		return err
	}
	if legacy {
		if _, err := tx.ExecContext(ctx, "ALTER TABLE jobs RENAME TO legacy_jobs; DROP INDEX IF EXISTS jobs_queue"); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, storeSchema); err != nil {
		return err
	}
	if legacy {
		// Preserve rowid so recent documents and equal-priority tasks retain their ordering.
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO jobs (rowid, id, name, media_type, state, created, enqueued, failure, can_retry)
				SELECT rowid, id, name, media_type, state, created, enqueued, failure, can_retry FROM legacy_jobs;
			INSERT INTO job_inputs (job_id, input) SELECT id, input FROM legacy_jobs;
			INSERT INTO job_results (job_id, result) SELECT id, result FROM legacy_jobs WHERE result IS NOT NULL;
			DROP TABLE legacy_jobs;
		`); err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", storeSchemaVersion))
	return err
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
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `
		INSERT INTO jobs (id, name, media_type, state, created, enqueued)
		SELECT ?, ?, ?, 'queued', ?, (SELECT coalesce(max(enqueued), 0) + 1 FROM jobs)
		WHERE (SELECT count(*) FROM jobs WHERE state = 'queued') < ?
	`, id, name, mediaType, time.Now().UnixMilli(), queueLimit)
	if err != nil {
		return "", err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return "", err
	}
	if count == 0 {
		return "", errQueueFull
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO job_inputs (job_id, input) VALUES (?, ?)", id, input); err != nil {
		return "", err
	}
	return id, tx.Commit()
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
	err := s.db.QueryRowContext(ctx, "SELECT name, media_type, input FROM jobs JOIN job_inputs ON job_id = id WHERE id = ?", id).
		Scan(&j.Name, &j.MediaType, &input)
	return j, input, err
}

func (s *store) result(ctx context.Context, id string) ([]byte, error) {
	var result []byte
	err := s.db.QueryRowContext(ctx, "SELECT result FROM job_results WHERE job_id = ?", id).
		Scan(&result)
	return result, err
}

func (s *store) finish(ctx context.Context, id string, state jobState, result []byte, failure string, retry bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	update, err := tx.ExecContext(ctx, `
		UPDATE jobs SET state = ?, failure = ?, can_retry = ? WHERE id = ? AND state = 'running'
	`, state, failure, retry, id)
	if err != nil {
		return err
	}
	count, err := update.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return errJobNotRunning
	}
	if state == succeeded {
		if _, err := tx.ExecContext(ctx, "INSERT INTO job_results (job_id, result) VALUES (?, ?)", id, result); err != nil {
			return err
		}
	}
	return tx.Commit()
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
