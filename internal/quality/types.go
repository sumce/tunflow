// Package quality schedules real node delay and HTTPS download speed probes.
// It owns one background worker per service so probes never run concurrently
// on resource-constrained routers, persists a bounded task history in SQLite's
// settings table and keeps task contexts independent of HTTP requests.
package quality

import (
	"context"
	"errors"
	"time"

	iface "github.com/sumce/tunflow/internal/interface"
	"github.com/sumce/tunflow/internal/subscription"
)

// Kind selects the measurement a task performs.
type Kind string

const (
	KindDelay Kind = "delay"
	KindSpeed Kind = "speed"
)

// Valid reports whether k is a supported task kind.
func (k Kind) Valid() bool {
	return k == KindDelay || k == KindSpeed
}

// State is the lifecycle state of a quality task.
type State string

const (
	StateQueued    State = "queued"
	StateRunning   State = "running"
	StateSucceeded State = "succeeded"
	StateFailed    State = "failed"
	StateCanceled  State = "canceled"
)

// Active reports whether the task is still queued or running.
func (s State) Active() bool {
	return s == StateQueued || s == StateRunning
}

// Terminal reports whether the task has reached a final state.
func (s State) Terminal() bool {
	return s == StateSucceeded || s == StateFailed || s == StateCanceled
}

// Stable error codes stored in Task.ErrorCode. Raw probe or database errors
// are never returned through this field.
const (
	ErrorInterrupted      = "interrupted"
	ErrorCanceled         = "canceled"
	ErrorNodeNotFound     = "node_not_found"
	ErrorCoreNotPrepared  = "core_not_prepared"
	ErrorTimeout          = "timeout"
	ErrorDelayTimeout     = "delay_timeout"
	ErrorDelayUnavailable = "delay_unavailable"
	ErrorDelayFailed      = "delay_failed"
	ErrorSpeedTimeout     = "speed_timeout"
	ErrorSpeedUnavailable = "speed_unavailable"
	ErrorSpeedFailed      = "speed_failed"
)

var (
	ErrNodeNotFound  = errors.New("quality: node not found")
	ErrTaskNotFound  = errors.New("quality: task not found")
	ErrInvalidKind   = errors.New("quality: invalid task kind")
	ErrServiceClosed = errors.New("quality: service is closed")
)

// Task is the JSON-visible state of one queued or completed measurement.
// StartedAt and FinishedAt are null until known. ProgressBytes is cumulative
// and is not persisted while a task is running.
type Task struct {
	ID                     string     `json:"id"`
	NodeID                 string     `json:"nodeId"`
	Kind                   Kind       `json:"kind"`
	State                  State      `json:"state"`
	ProgressBytes          int64      `json:"progressBytes"`
	DownloadBytesPerSecond int64      `json:"downloadBytesPerSecond"`
	LatencyMs              int        `json:"latencyMs"`
	TTFBMs                 int64      `json:"ttfbMs"`
	ElapsedMs              int64      `json:"elapsedMs"`
	StartedAt              *time.Time `json:"startedAt"`
	FinishedAt             *time.Time `json:"finishedAt"`
	CreatedAt              time.Time  `json:"createdAt"`
	UpdatedAt              time.Time  `json:"updatedAt"`
	ErrorCode              string     `json:"errorCode"`
}

func copyTask(task Task) Task {
	clone := task
	if task.StartedAt != nil {
		value := *task.StartedAt
		clone.StartedAt = &value
	}
	if task.FinishedAt != nil {
		value := *task.FinishedAt
		clone.FinishedAt = &value
	}
	return clone
}

// Catalog is the narrow subscription.Manager surface needed for scheduling.
type Catalog interface {
	GetNode(ctx context.Context, id string) (subscription.Node, bool, error)
	TestNodeDelay(ctx context.Context, id string) (subscription.DelayResult, error)
}

// SpeedTester is implemented by *iface.Manager.
type SpeedTester interface {
	TestNodeSpeed(ctx context.Context, node subscription.Node, opts iface.SpeedTestOptions) (iface.SpeedTestResult, error)
}

// Settings is the subset of *storage.Store used for bounded history.
type Settings interface {
	GetSetting(ctx context.Context, key string) (string, bool, error)
	SetSetting(ctx context.Context, key, value string) error
}

// Options configures a Service. All three collaborators are required.
type Options struct {
	Catalog  Catalog
	Speed    SpeedTester
	Settings Settings
	Now      func() time.Time
}

const (
	// HistoryKey is the SQLite settings key holding bounded task JSON.
	HistoryKey = "quality.tasks.v1"
	// MaxHistory is the maximum number of persisted task records. The persisted
	// document never contains more than this many entries.
	MaxHistory = 200
)
