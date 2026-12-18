package jobs

import (
	"context"
	"encoding/json"
	"log"
	"strings"
	"sync"
	"time"

	"superwork/internal/store"
)

type Handler func(ctx context.Context, payload json.RawMessage) error

type Job struct {
	ID       int64
	Kind     string
	Payload  json.RawMessage
	Attempts int
}

// Enqueue inserts a job using the pool (or a tx-aware helper below).
func Enqueue(ctx context.Context, db store.DBTX, kind string, payload any, runAfter ...time.Time) (int64, error) {
	if payload == nil {
		payload = map[string]any{}
	}
	b, _ := json.Marshal(payload)
	after := time.Now()
	if len(runAfter) > 0 && !runAfter[0].IsZero() {
		after = runAfter[0]
	}
	var id int64
	err := db.QueryRow(ctx, `INSERT INTO jobs(kind,payload,run_after) VALUES ($1,$2,$3) RETURNING id`, kind, b, after).Scan(&id)
	return id, err
}

type Worker struct {
	st          *store.Store
	id          string
	handlers    map[string]Handler
	poll        time.Duration
	concurrency int
	wg          sync.WaitGroup
	cancel      context.CancelFunc
}

func NewWorker(st *store.Store, id string, poll time.Duration, concurrency int) *Worker {
	if concurrency <= 0 {
		concurrency = 4
	}
	if poll <= 0 {
		poll = 300 * time.Millisecond
	}
	return &Worker{st: st, id: id, handlers: map[string]Handler{}, poll: poll, concurrency: concurrency}
}

func (w *Worker) Handle(kind string, h Handler) { w.handlers[kind] = h }

func (w *Worker) Start(ctx context.Context) {
	ctx, cancel := context.WithCancel(ctx)
	w.cancel = cancel
	for i := 0; i < w.concurrency; i++ {
		w.wg.Add(1)
		go func() {
			defer w.wg.Done()
			for {
				select {
				case <-ctx.Done():
					return
				default:
				}
				job, err := w.claim(ctx)
				if err != nil {
					if ctx.Err() == nil {
						log.Printf("[worker %s] claim error: %v", w.id, err)
						time.Sleep(w.poll)
					}
					continue
				}
				if job == nil {
					select {
					case <-ctx.Done():
						return
					case <-time.After(w.poll):
					}
					continue
				}
				w.process(ctx, job)
			}
		}()
	}
}

func (w *Worker) Stop() {
	if w.cancel != nil {
		w.cancel()
	}
	w.wg.Wait()
}

func (w *Worker) claim(ctx context.Context) (*Job, error) {
	var j Job
	var payload []byte
	err := w.st.Pool.QueryRow(ctx, `
		UPDATE jobs SET status='running', locked_by=$1, locked_until=now() + interval '10 minutes', attempts=attempts+1, updated_at=now()
		WHERE id = (
			SELECT id FROM jobs WHERE status='queued' AND run_after <= now()
			ORDER BY run_after, id FOR UPDATE SKIP LOCKED LIMIT 1
		)
		RETURNING id, kind, payload, attempts`, w.id).Scan(&j.ID, &j.Kind, &payload, &j.Attempts)
	if store.IsNoRows(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	j.Payload = payload
	return &j, nil
}

func (w *Worker) process(ctx context.Context, j *Job) {
	h, ok := w.handlers[j.Kind]
	if !ok {
		w.fail(ctx, j, "no handler for kind "+j.Kind)
		return
	}
	defer func() {
		if r := recover(); r != nil {
			log.Printf("[worker] panic in job %d (%s): %v", j.ID, j.Kind, r)
		}
	}()
	if err := h(ctx, j.Payload); err != nil {
		w.fail(ctx, j, err.Error())
		return
	}
	_, _ = w.st.Pool.Exec(ctx, `UPDATE jobs SET status='done', updated_at=now(), last_error='' WHERE id=$1`, j.ID)
}

func (w *Worker) fail(ctx context.Context, j *Job, msg string) {
	if len(msg) > 2000 {
		msg = msg[:2000]
	}
	if j.Attempts >= 5 {
		_, _ = w.st.Pool.Exec(ctx, `UPDATE jobs SET status='dead', last_error=$2, updated_at=now() WHERE id=$1`, j.ID, msg)
		return
	}
	backoff := time.Duration(j.Attempts*j.Attempts) * time.Second
	_, _ = w.st.Pool.Exec(ctx, `UPDATE jobs SET status='queued', last_error=$2, run_after=$3, updated_at=now() WHERE id=$1`, j.ID, msg, time.Now().Add(backoff))
}

// ResetStale is called at startup: jobs locked by a dead process return to queued.
// v1 assumes a single active superwork instance per database (see ADR-003).
func ResetStale(ctx context.Context, st *store.Store, instanceID string) error {
	_, err := st.Pool.Exec(ctx, `UPDATE jobs SET status='queued', locked_by=NULL, locked_until=NULL, updated_at=now() WHERE status='running'`)
	return err
}

// BuildKey is a tiny helper to avoid fmt in callers.
func BuildKey(parts ...string) string { return strings.Join(parts, ":") }
