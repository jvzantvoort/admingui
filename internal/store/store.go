// Package store keeps the SQLite run index behind the History tab (docs/DESIGN.md
// section 10).
//
// The index is a cache: run.json in each run directory is the source of truth, and
// Reindex rebuilds the index from the run directories. The schema is versioned with
// PRAGMA user_version and migrated by the numbered SQL files in migrations/.
package store

import (
	"database/sql"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	_ "github.com/mattn/go-sqlite3" // registers the "sqlite3" driver

	"github.com/jvzantvoort/admingui/internal/project"
	"github.com/jvzantvoort/admingui/internal/runner"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

// timeLayout is fixed-width so that times sort correctly as text.
const timeLayout = "2006-01-02T15:04:05.000000000Z"

// Store is an open run index. It is safe for concurrent use.
type Store struct {
	db *sql.DB
}

// Open opens or creates the index at path and migrates it to the current schema.
func Open(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	// WAL lets the GUI read while a CLI writes; the busy timeout covers short write locks.
	dsn := "file:" + path + "?_journal_mode=WAL&_busy_timeout=5000&_txlock=immediate"
	db, err := sql.Open("sqlite3", dsn)
	if err != nil {
		return nil, err
	}
	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, fmt.Errorf("store: %s: %w", path, err)
	}
	return s, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

type migration struct {
	version int
	name    string
	sql     string
}

func migrations() ([]migration, error) {
	entries, err := fs.ReadDir(migrationFiles, "migrations")
	if err != nil {
		return nil, err
	}
	var out []migration
	for _, e := range entries {
		num, _, ok := strings.Cut(e.Name(), "_")
		v, err := strconv.Atoi(num)
		if !ok || err != nil || !strings.HasSuffix(e.Name(), ".sql") {
			return nil, fmt.Errorf("bad migration file name %q", e.Name())
		}
		b, err := migrationFiles.ReadFile("migrations/" + e.Name())
		if err != nil {
			return nil, err
		}
		out = append(out, migration{version: v, name: e.Name(), sql: string(b)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].version < out[j].version })
	for i, m := range out {
		if m.version != i+1 {
			return nil, fmt.Errorf("migrations must be numbered 1, 2, …: %s", m.name)
		}
	}
	return out, nil
}

// SchemaVersion is the schema version this build migrates to.
func SchemaVersion() int {
	ms, _ := migrations()
	return len(ms)
}

func (s *Store) migrate() error {
	ms, err := migrations()
	if err != nil {
		return err
	}
	var current int
	if err := s.db.QueryRow("PRAGMA user_version").Scan(&current); err != nil {
		return err
	}
	if current > len(ms) {
		return fmt.Errorf("the run index has schema version %d, but this admingui only knows %d: it was written by a newer version",
			current, len(ms))
	}
	for _, m := range ms[current:] {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		// user_version is transactional in SQLite, so a failed migration leaves no trace.
		if _, err := tx.Exec(m.sql); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("migration %s: %w", m.name, err)
		}
		if _, err := tx.Exec(fmt.Sprintf("PRAGMA user_version = %d", m.version)); err != nil {
			_ = tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

// Run is one indexed run.
type Run struct {
	RunID       string
	Project     string
	Task        string
	State       runner.State
	ExitCode    *int
	Error       string
	CreatedAt   time.Time
	StartedAt   *time.Time
	EndedAt     *time.Time
	Duration    time.Duration // 0 until the run has ended
	RunDir      string
	ArtifactDir string
	Parameters  map[string]string
}

// execer is satisfied by *sql.DB and *sql.Tx.
type execer interface {
	Exec(query string, args ...any) (sql.Result, error)
}

func formatTime(t *time.Time) any {
	if t == nil || t.IsZero() {
		return nil
	}
	return t.UTC().Format(timeLayout)
}

// Put adds or updates a run from its metadata.
func (s *Store) Put(m *runner.Meta, runDir string) error { return put(s.db, m, runDir) }

func put(db execer, m *runner.Meta, runDir string) error {
	params, err := json.Marshal(m.Parameters)
	if err != nil {
		return err
	}
	if m.Parameters == nil {
		params = []byte("{}")
	}
	var duration any
	if m.EndedAt != nil && m.StartedAt != nil {
		duration = m.EndedAt.Sub(*m.StartedAt).Milliseconds()
	}
	var exitCode any
	if m.ExitCode != nil {
		exitCode = *m.ExitCode
	}
	_, err = db.Exec(`
INSERT INTO runs (run_id, project, task, state, exit_code, error, created_at, started_at, ended_at,
                  duration_ms, run_dir, artifact_dir, parameters)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (run_id) DO UPDATE SET
  state = excluded.state, exit_code = excluded.exit_code, error = excluded.error,
  started_at = excluded.started_at, ended_at = excluded.ended_at, duration_ms = excluded.duration_ms,
  run_dir = excluded.run_dir, artifact_dir = excluded.artifact_dir, parameters = excluded.parameters`,
		m.RunID, m.Project, m.Task, string(m.State), exitCode, m.Error, formatTime(&m.CreatedAt),
		formatTime(m.StartedAt), formatTime(m.EndedAt), duration, runDir, m.ArtifactDir, string(params))
	return err
}

const runColumns = `run_id, project, task, state, exit_code, error, created_at, started_at, ended_at,
duration_ms, run_dir, artifact_dir, parameters`

func scanRuns(rows *sql.Rows) ([]Run, error) {
	defer rows.Close()
	var out []Run
	for rows.Next() {
		var r Run
		var state, created, params string
		var exitCode, durationMS sql.NullInt64
		var started, ended sql.NullString
		if err := rows.Scan(&r.RunID, &r.Project, &r.Task, &state, &exitCode, &r.Error, &created,
			&started, &ended, &durationMS, &r.RunDir, &r.ArtifactDir, &params); err != nil {
			return nil, err
		}
		r.State = runner.State(state)
		if exitCode.Valid {
			c := int(exitCode.Int64)
			r.ExitCode = &c
		}
		var err error
		if r.CreatedAt, err = time.Parse(timeLayout, created); err != nil {
			return nil, err
		}
		for _, p := range []struct {
			src sql.NullString
			dst **time.Time
		}{{started, &r.StartedAt}, {ended, &r.EndedAt}} {
			if p.src.Valid {
				t, err := time.Parse(timeLayout, p.src.String)
				if err != nil {
					return nil, err
				}
				*p.dst = &t
			}
		}
		r.Duration = time.Duration(durationMS.Int64) * time.Millisecond
		if err := json.Unmarshal([]byte(params), &r.Parameters); err != nil {
			return nil, fmt.Errorf("run %s: parameters: %w", r.RunID, err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Runs returns a task's runs, newest first. limit <= 0 means all.
func (s *Store) Runs(projectName, taskID string, limit int) ([]Run, error) {
	q := `SELECT ` + runColumns + ` FROM runs WHERE project = ? AND task = ? ORDER BY run_id DESC`
	args := []any{projectName, taskID}
	if limit > 0 {
		q += ` LIMIT ?`
		args = append(args, limit)
	}
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	return scanRuns(rows)
}

// Get returns one run; ok is false if it is not indexed.
func (s *Store) Get(runID string) (r Run, ok bool, err error) {
	rows, err := s.db.Query(`SELECT `+runColumns+` FROM runs WHERE run_id = ?`, runID)
	if err != nil {
		return Run{}, false, err
	}
	runs, err := scanRuns(rows)
	if err != nil || len(runs) == 0 {
		return Run{}, false, err
	}
	return runs[0], true, nil
}

// Latest returns the newest run of each task of a project, by task ID. The project tree
// shows its state.
func (s *Store) Latest(projectName string) (map[string]Run, error) {
	rows, err := s.db.Query(`SELECT `+runColumns+` FROM runs r
WHERE project = ? AND run_id = (SELECT MAX(run_id) FROM runs WHERE project = r.project AND task = r.task)`, projectName)
	if err != nil {
		return nil, err
	}
	runs, err := scanRuns(rows)
	if err != nil {
		return nil, err
	}
	out := make(map[string]Run, len(runs))
	for _, r := range runs {
		out[r.Task] = r
	}
	return out, nil
}

// Active returns the runs the index has as QUEUED or RUNNING, oldest first. Callers
// should confirm them with runner.Inspect, which detects lost runs.
func (s *Store) Active() ([]Run, error) {
	rows, err := s.db.Query(`SELECT ` + runColumns + ` FROM runs WHERE state IN ('QUEUED', 'RUNNING') ORDER BY run_id`)
	if err != nil {
		return nil, err
	}
	return scanRuns(rows)
}

// SyncTask brings the index of one task in line with its run directories: it adds and
// updates runs found on disk (marking lost runs on the way) and drops rows whose run
// directory is gone.
func (s *Store) SyncTask(p *project.Project, taskID string) error {
	taskDir := filepath.Join(p.CacheDir, taskID)
	metas, err := runner.ListRuns(taskDir)
	if err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer rollback(tx)
	seen := map[string]bool{}
	for _, m := range metas {
		if m.Project != p.Name || m.Task != taskID {
			continue // a copied or moved run directory; it belongs elsewhere
		}
		seen[m.RunID] = true
		if err := put(tx, m, p.RunDir(taskID, m.RunID)); err != nil {
			return err
		}
	}
	rows, err := tx.Query(`SELECT run_id FROM runs WHERE project = ? AND task = ?`, p.Name, taskID)
	if err != nil {
		return err
	}
	var gone []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		if !seen[id] {
			gone = append(gone, id)
		}
	}
	rows.Close()
	for _, id := range gone {
		if _, err := tx.Exec(`DELETE FROM runs WHERE run_id = ?`, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ReindexStats summarises a Reindex.
type ReindexStats struct {
	Projects, Tasks, Runs int
}

// Reindex rebuilds the whole index from the run directories of the given projects.
// Rows of other projects are dropped.
func (s *Store) Reindex(projects []*project.Project) (ReindexStats, error) {
	var st ReindexStats
	tx, err := s.db.Begin()
	if err != nil {
		return st, err
	}
	defer rollback(tx)
	if _, err := tx.Exec(`DELETE FROM runs`); err != nil {
		return st, err
	}
	for _, p := range projects {
		st.Projects++
		entries, err := os.ReadDir(p.CacheDir)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return st, err
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			metas, err := runner.ListRuns(filepath.Join(p.CacheDir, e.Name()))
			if err != nil {
				return st, err
			}
			counted := false
			for _, m := range metas {
				if m.Project != p.Name || m.Task != e.Name() {
					continue
				}
				if err := put(tx, m, p.RunDir(e.Name(), m.RunID)); err != nil {
					return st, err
				}
				st.Runs++
				if !counted {
					st.Tasks++
					counted = true
				}
			}
		}
	}
	return st, tx.Commit()
}

// Prune keeps the newest keep finished runs of a task and deletes the older ones: their
// run directories in the cache and their rows. Active runs are never pruned, and
// artifact directories (the reports) are left alone. It returns the pruned run IDs.
func (s *Store) Prune(p *project.Project, taskID string, keep int, dryRun bool) ([]string, error) {
	if keep < 1 {
		return nil, errors.New("store: keep must be at least 1")
	}
	if err := s.SyncTask(p, taskID); err != nil {
		return nil, err
	}
	runs, err := s.Runs(p.Name, taskID, 0)
	if err != nil {
		return nil, err
	}
	var pruned []string
	kept := 0
	taskDir := filepath.Join(p.CacheDir, taskID)
	for _, r := range runs {
		if !r.State.Done() {
			continue
		}
		if kept < keep {
			kept++
			continue
		}
		// Only ever remove <cache dir>/<task>/<valid run id>.
		dir := filepath.Join(taskDir, r.RunID)
		if _, err := runner.ParseRunID(r.RunID); err != nil || filepath.Dir(dir) != taskDir {
			return pruned, fmt.Errorf("store: refusing to prune unexpected run %q", r.RunID)
		}
		pruned = append(pruned, r.RunID)
		if dryRun {
			continue
		}
		if err := os.RemoveAll(dir); err != nil {
			return pruned, err
		}
		if _, err := s.db.Exec(`DELETE FROM runs WHERE run_id = ?`, r.RunID); err != nil {
			return pruned, err
		}
	}
	return pruned, nil
}

// rollback ends a transaction that was not committed. After a Commit it returns
// sql.ErrTxDone, which is expected and ignored.
func rollback(tx *sql.Tx) { _ = tx.Rollback() }
