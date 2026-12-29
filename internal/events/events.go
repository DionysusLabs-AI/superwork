package events

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"

	"superwork/internal/store"
)

// Event types (event/v1)
const (
	RunStarted       = "run.started"
	RunStatusChanged = "run.status_changed"
	RunFinished      = "run.finished"
	MessageDelta     = "message.delta"
	MessageCompleted = "message.completed"
	ToolRequested    = "tool.requested"
	ToolResult       = "tool.result"
	ToolFailed       = "tool.failed"
	ApprovalRequired = "approval.required"
	ApprovalDecided  = "approval.decided"
	NodeStarted      = "workflow.node.started"
	NodeCompleted    = "workflow.node.completed"
	NodeFailed       = "workflow.node.failed"
	CallableInvoked  = "callable.invoked"
	CheckpointSaved  = "checkpoint.saved"
	ErrorEvent       = "error"
)

type Event struct {
	Schema   string         `json:"schema"`
	EventID  string         `json:"event_id"`
	RunID    uuid.UUID      `json:"run_id"`
	Seq      int            `json:"seq"`
	TS       string         `json:"ts"`
	Type     string         `json:"type"`
	Data     map[string]any `json:"data"`
	Hash     string         `json:"hash"`
	PrevHash string         `json:"prev_hash"`
}

// Emitter appends hash-chained events to run_events. It is safe for concurrent use.
type Emitter struct {
	st       *store.Store
	runID    uuid.UUID
	mu       sync.Mutex
	seq      int
	prevHash string
}

func NewEmitter(ctx context.Context, st *store.Store, runID uuid.UUID) (*Emitter, error) {
	e := &Emitter{st: st, runID: runID}
	err := st.Pool.QueryRow(ctx, `SELECT seq, hash FROM run_events WHERE run_id=$1 ORDER BY seq DESC LIMIT 1`, runID).Scan(&e.seq, &e.prevHash)
	if err != nil && !store.IsNoRows(err) {
		return nil, err
	}
	return e, nil
}

func (e *Emitter) Seq() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.seq
}

// Emit persists one event and returns it.
func (e *Emitter) Emit(ctx context.Context, typ string, data map[string]any) (*Event, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if data == nil {
		data = map[string]any{}
	}
	now := time.Now().UTC()
	ev := &Event{
		Schema: "event/v1", EventID: uuid.NewString(), RunID: e.runID,
		Seq: e.seq + 1, TS: now.Format(time.RFC3339Nano), Type: typ, Data: data, PrevHash: e.prevHash,
	}
	h := e.hashEvent(ev)
	ev.Hash = h
	dataJSON, _ := json.Marshal(ev.Data)
	_, err := e.st.Pool.Exec(ctx, `INSERT INTO run_events(run_id,seq,type,data,hash,prev_hash,created_at) VALUES ($1,$2,$3,$4,$5,$6,$7)`,
		e.runID, ev.Seq, ev.Type, dataJSON, ev.Hash, ev.PrevHash, now)
	if err != nil {
		return nil, fmt.Errorf("emit event: %w", err)
	}
	e.seq = ev.Seq
	e.prevHash = ev.Hash
	return ev, nil
}

func (e *Emitter) hashEvent(ev *Event) string {
	// Deterministic: json.Marshal sorts map keys.
	payload, _ := json.Marshal(struct {
		Schema   string         `json:"schema"`
		EventID  string         `json:"event_id"`
		RunID    string         `json:"run_id"`
		Seq      int            `json:"seq"`
		TS       string         `json:"ts"`
		Type     string         `json:"type"`
		Data     map[string]any `json:"data"`
		PrevHash string         `json:"prev_hash"`
	}{ev.Schema, ev.EventID, ev.RunID.String(), ev.Seq, ev.TS, ev.Type, ev.Data, ev.PrevHash})
	sum := sha256.Sum256([]byte(ev.PrevHash + "|" + string(payload)))
	return hex.EncodeToString(sum[:])
}

// StoredEvent is a row read back from run_events.
type StoredEvent struct {
	Seq      int            `json:"seq"`
	Type     string         `json:"type"`
	Data     map[string]any `json:"data"`
	Hash     string         `json:"hash"`
	PrevHash string         `json:"prev_hash"`
	TS       string         `json:"ts"`
	RunID    string         `json:"run_id"`
	EventID  string         `json:"event_id"`
	Schema   string         `json:"schema"`
}

func List(ctx context.Context, st *store.Store, runID uuid.UUID, afterSeq int) ([]StoredEvent, error) {
	rows, err := st.Pool.Query(ctx, `SELECT seq,type,data,hash,prev_hash,created_at FROM run_events WHERE run_id=$1 AND seq>$2 ORDER BY seq`, runID, afterSeq)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []StoredEvent{}
	for rows.Next() {
		var ev StoredEvent
		var raw []byte
		var ts time.Time
		if err := rows.Scan(&ev.Seq, &ev.Type, &raw, &ev.Hash, &ev.PrevHash, &ts); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(raw, &ev.Data)
		ev.TS = ts.UTC().Format(time.RFC3339Nano)
		ev.RunID = runID.String()
		ev.Schema = "event/v1"
		ev.EventID = fmt.Sprintf("%s-%d", runID.String()[:8], ev.Seq)
		out = append(out, ev)
	}
	return out, rows.Err()
}

// Delta is an ephemeral stream event (e.g. model token delta) fanned out in-process only.
// Deltas are intentionally not persisted to run_events: the final message is persisted once
// as message.completed, and persisting every token would bloat the hash-chained event log.
type Delta struct {
	Type string         `json:"type"`
	Data map[string]any `json:"data"`
	TS   string         `json:"ts"`
}

// Hub is an in-process pub/sub keyed by run ID for ephemeral deltas.
type Hub struct {
	mu   sync.RWMutex
	subs map[uuid.UUID]map[chan Delta]struct{}
}

// DefaultHub is shared by the agent runtime (publisher) and SSE endpoints (subscribers).
var DefaultHub = NewHub()

func NewHub() *Hub { return &Hub{subs: map[uuid.UUID]map[chan Delta]struct{}{}} }

// Subscribe returns a buffered channel of deltas for a run and an unsubscribe function.
func (h *Hub) Subscribe(runID uuid.UUID) (<-chan Delta, func()) {
	ch := make(chan Delta, 256)
	h.mu.Lock()
	if h.subs[runID] == nil {
		h.subs[runID] = map[chan Delta]struct{}{}
	}
	h.subs[runID][ch] = struct{}{}
	h.mu.Unlock()
	cancel := func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		m, ok := h.subs[runID]
		if !ok {
			return
		}
		if _, exists := m[ch]; exists {
			delete(m, ch)
			close(ch)
		}
		if len(m) == 0 {
			delete(h.subs, runID)
		}
	}
	return ch, cancel
}

// Publish fans out one delta without blocking; slow subscribers drop rather than stall the run.
func (h *Hub) Publish(runID uuid.UUID, typ string, data map[string]any) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	subs := h.subs[runID]
	if len(subs) == 0 {
		return
	}
	d := Delta{Type: typ, Data: data, TS: time.Now().UTC().Format(time.RFC3339Nano)}
	for ch := range subs {
		select {
		case ch <- d:
		default:
		}
	}
}

// Delta publishes an ephemeral event for this emitter's run (no database write).
func (e *Emitter) Delta(typ string, data map[string]any) {
	if e == nil {
		return
	}
	DefaultHub.Publish(e.runID, typ, data)
}
