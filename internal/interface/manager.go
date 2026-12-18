package iface

import (
	"compress/gzip"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/sumce/tunflow/internal/core"
	"github.com/sumce/tunflow/internal/subscription"
)

const (
	timestampLayout          = time.RFC3339
	maxCoreBinaryBytes       = int64(128 << 20)
	requiredRuntimeFreeBytes = uint64(64 << 20)
	runtimeVerifyTimeout     = 10 * time.Second
	engineStartupTimeout     = 15 * time.Second
	exitPreflightTimeout     = 15 * time.Second
	switchOperationTimeout   = 60 * time.Second
	rollbackOperationTimeout = 45 * time.Second
	runtimeOperationTimeout  = 60 * time.Second
)

type Options struct {
	DB         *sql.DB
	DataDir    string
	RuntimeDir string
	Artifacts  ArtifactSource
	Backend    Backend
	Nodes      NodeProvider
	Delay      DelayBackend
	Now        func() time.Time
	Logger     *slog.Logger
	// PolicyCheckInterval controls how often a running interface's TUN and
	// policy are re-verified. Zero uses 2s.
	PolicyCheckInterval time.Duration
}

// Manager owns interface persistence and the lifecycle of the native shared
// engine and the isolated legacy single-source engine. All runtime mutations are serialised; the API itself remains
// loopback-only through the existing write protection.
type Manager struct {
	db                  *sql.DB
	dataDir             string
	runtimeDir          string
	artifacts           ArtifactSource
	backend             Backend
	nodes               NodeProvider
	delay               DelayBackend
	now                 func() time.Time
	logger              *slog.Logger
	policyCheckInterval time.Duration

	mu        sync.Mutex
	runtime   map[string]*runtimeInstance
	shared    sharedEngine
	dedicated map[string]*sharedEngine
	shutdown  bool
	exitProbe sync.Mutex
	history   historyStore
}

type runtimeInstance struct {
	handle   EngineHandle
	spec     EngineSpec
	stopping bool
}

type readyMarker struct {
	Version string `json:"version"`
	Arch    string `json:"arch"`
}

func NewManager(opts Options) (*Manager, error) {
	if opts.DB == nil {
		return nil, errors.New("interface: database is required")
	}
	if strings.TrimSpace(opts.DataDir) == "" {
		return nil, errors.New("interface: data directory is required")
	}
	if opts.Artifacts == nil {
		return nil, errors.New("interface: artifact source is required")
	}
	absDataDir, err := filepath.Abs(strings.TrimSpace(opts.DataDir))
	if err != nil {
		return nil, fmt.Errorf("interface: resolve data directory: %w", err)
	}
	runtimeDir := strings.TrimSpace(opts.RuntimeDir)
	if runtimeDir == "" {
		runtimeDir = filepath.Join(absDataDir, "runtime")
	} else {
		runtimeDir, err = filepath.Abs(runtimeDir)
		if err != nil {
			return nil, fmt.Errorf("interface: resolve runtime directory: %w", err)
		}
	}
	backend := opts.Backend
	if backend == nil {
		backend = newPlatformBackend()
	}
	delay := opts.Delay
	if delay == nil {
		delay = newPlatformDelayBackend()
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	policyCheckInterval := opts.PolicyCheckInterval
	if policyCheckInterval <= 0 {
		policyCheckInterval = 2 * time.Second
	}
	return &Manager{
		db:                  opts.DB,
		dataDir:             filepath.Clean(absDataDir),
		runtimeDir:          filepath.Clean(runtimeDir),
		artifacts:           opts.Artifacts,
		backend:             backend,
		nodes:               opts.Nodes,
		delay:               delay,
		now:                 now,
		logger:              logger,
		policyCheckInterval: policyCheckInterval,
		runtime:             make(map[string]*runtimeInstance),
	}, nil
}

func (m *Manager) List(ctx context.Context) ([]Interface, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	result, err := m.listLocked(ctx)
	if err != nil {
		return nil, err
	}
	if err := m.decorateNodeNames(ctx, result); err != nil {
		return nil, err
	}
	return result, nil
}

func (m *Manager) Get(ctx context.Context, id string) (Interface, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	item, err := m.get(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return Interface{}, false, nil
	}
	if err != nil {
		return Interface{}, false, err
	}
	items := []Interface{item}
	if err := m.decorateNodeNames(ctx, items); err != nil {
		return Interface{}, false, err
	}
	return items[0], true, nil
}

func (m *Manager) get(ctx context.Context, id string) (Interface, error) {
	row := m.db.QueryRowContext(ctx, `SELECT id, name, source_ip, exit_mode, node_id, socks5_host, socks5_port,
		socks5_username, socks5_password, state, last_error, core_version, device, created_at, updated_at
		FROM interfaces WHERE id = ?`, id)
	item, err := scanInterface(row)
	if err != nil {
		return Interface{}, err
	}
	return item, nil
}

// requireNode resolves the selected node before an interface mutation. The
// subscription package owns deduplication and reference protection; the
// manager only needs to prove the node exists before storing its ID.
func (m *Manager) requireNode(ctx context.Context, id string) (subscription.Node, error) {
	if m.nodes == nil {
		return subscription.Node{}, invalid("node provider is unavailable")
	}
	node, ok, err := m.nodes.GetNode(ctx, id)
	if err != nil {
		return subscription.Node{}, fmt.Errorf("%w: resolve selected node: %v", ErrBackend, err)
	}
	if !ok {
		return subscription.Node{}, invalid("selected node does not exist")
	}
	return node, nil
}

// decorateNodeNames adds the display name used by list/detail responses. The
// name is deliberately not persisted: the node remains the single source of
// truth for its label.
func (m *Manager) decorateNodeNames(ctx context.Context, items []Interface) error {
	for i := range items {
		if items[i].ExitMode == ExitModePolicy {
			p, err := m.policyLocked(ctx, items[i].ID)
			if err != nil {
				return err
			}
			items[i].LogicalName, items[i].Revision = p.LogicalName, p.Revision
			if p.Applied != nil {
				items[i].RuleCount = len(p.Applied.Rules)
			}
			if items[i].State == StateRunning && !m.engineFor(items[i].ID).active(items[i].ID) {
				items[i].State = StateError
			}
		}
		if m.nodes == nil || items[i].NodeID == "" {
			continue
		}
		node, ok, err := m.nodes.GetNode(ctx, items[i].NodeID)
		if err != nil {
			return fmt.Errorf("interface: resolve node name: %w", err)
		}
		if ok {
			items[i].NodeName = node.Name
		}
	}
	return nil
}

func scanInterface(scanner interface{ Scan(...any) error }) (Interface, error) {
	var (
		item                 Interface
		createdAt, updatedAt string
	)
	if err := scanner.Scan(&item.ID, &item.Name, &item.SourceIP, &item.ExitMode, &item.NodeID,
		&item.Socks5Host, &item.Socks5Port, &item.Socks5Username, &item.Socks5Password,
		&item.State, &item.LastError,
		&item.CoreVersion, &item.Device, &createdAt, &updatedAt); err != nil {
		return Interface{}, err
	}
	item.HasCredentials = item.Socks5Username != "" || item.Socks5Password != ""
	var err error
	if item.CreatedAt, err = time.Parse(timestampLayout, createdAt); err != nil {
		return Interface{}, fmt.Errorf("interface: parse created_at: %w", err)
	}
	if item.UpdatedAt, err = time.Parse(timestampLayout, updatedAt); err != nil {
		return Interface{}, fmt.Errorf("interface: parse updated_at: %w", err)
	}
	return item, nil
}

func (m *Manager) Create(ctx context.Context, req CreateRequest) (Interface, error) {
	if req.ExitMode == ExitModePolicy || (req.SourceIP == "" && req.ExitMode == "") {
		return m.createNative(ctx, req)
	}
	normalized, err := normalizeCreate(req)
	if err != nil {
		return Interface{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.shutdown {
		return Interface{}, ErrBackend
	}
	var count int
	if err := m.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM interfaces WHERE exit_mode<>'policy' OR name=?`, normalized.Name).Scan(&count); err != nil {
		return Interface{}, fmt.Errorf("interface: count: %w", err)
	}
	if count > 0 {
		return Interface{}, ErrExists
	}
	var selectedNode subscription.Node
	if normalized.ExitMode == ExitModeNode {
		selectedNode, err = m.requireNode(ctx, normalized.NodeID)
		if err != nil {
			return Interface{}, err
		}
	}
	version, err := m.preparedCoreLocked(ctx)
	if err != nil {
		return Interface{}, err
	}
	if version == "" {
		return Interface{}, ErrCoreNotReady
	}
	id, err := newInterfaceID()
	if err != nil {
		return Interface{}, err
	}
	now := m.now().UTC()
	item := Interface{
		ID: id, Name: normalized.Name, SourceIP: normalized.SourceIP,
		ExitMode: normalized.ExitMode, NodeID: normalized.NodeID, NodeName: selectedNode.Name,
		Socks5Host: normalized.Socks5Host, Socks5Port: normalized.Socks5Port,
		Socks5Username: normalized.Socks5Username, Socks5Password: normalized.Socks5Password,
		HasCredentials: normalized.Socks5Username != "" || normalized.Socks5Password != "",
		State:          StateStopped, CoreVersion: version, Device: deviceName(id),
		CreatedAt: now, UpdatedAt: now,
	}
	if err := insertInterface(ctx, m.db, item); err != nil {
		return Interface{}, err
	}
	return item, nil
}

func insertInterface(ctx context.Context, db interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}, item Interface) error {
	_, err := db.ExecContext(ctx, `INSERT INTO interfaces (id, name, source_ip, exit_mode, node_id,
		socks5_host, socks5_port,
		socks5_username, socks5_password, state, last_error, core_version, device, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		item.ID, item.Name, item.SourceIP, item.ExitMode, item.NodeID, item.Socks5Host, item.Socks5Port,
		item.Socks5Username, item.Socks5Password, item.State, item.LastError,
		item.CoreVersion, item.Device, item.CreatedAt.UTC().Format(timestampLayout),
		item.UpdatedAt.UTC().Format(timestampLayout))
	if err != nil {
		return fmt.Errorf("interface: insert: %w", err)
	}
	return nil
}

func (m *Manager) Start(ctx context.Context, id string) (Interface, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.shutdown {
		return Interface{}, ErrBackend
	}
	item, err := m.get(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return Interface{}, ErrNotFound
	}
	if err != nil {
		return Interface{}, err
	}
	if item.ExitMode == ExitModePolicy {
		return m.setNativeLocked(ctx, item, true, false)
	}
	if inst := m.runtime[id]; inst != nil {
		return item, nil
	}
	opCtx, cancel := detachedOperationContext(ctx, runtimeOperationTimeout)
	defer cancel()
	return m.startLocked(opCtx, item)
}

// startLocked starts an engine and policy for item, persisting running/error.
// Caller holds m.mu.
func (m *Manager) startLocked(ctx context.Context, item Interface) (Interface, error) {
	handle, spec, err := m.launchLocked(ctx, item, item.CoreVersion)
	if err != nil {
		return m.recordStartFailureLocked(ctx, item, err)
	}
	item.State = StateRunning
	item.LastError = ""
	item.CoreVersion = spec.CoreVersion
	item.Device = spec.Device
	item.UpdatedAt = m.now().UTC()
	if err := m.updateLocked(ctx, item); err != nil {
		m.stopLaunchedLocked(handle, spec)
		return m.recordStartFailureLocked(ctx, item, err)
	}
	if err := m.finishLaunchLocked(ctx, handle, spec); err != nil {
		m.stopLaunchedLocked(handle, spec)
		return m.recordStartFailureLocked(ctx, item, err)
	}
	return item, nil
}

// Release a pending guard only after policy verification and persistence.
// This also recovers guards left by an interrupted switch on Restore/Start.
func (m *Manager) finishLaunchLocked(ctx context.Context, handle EngineHandle, spec EngineSpec) error {
	if !engineHandleAlive(handle) {
		return errors.New("engine exited before the switch completed")
	}
	if err := m.backend.ReleaseTraffic(ctx, spec.InterfaceID); err != nil {
		return err
	}
	inst := &runtimeInstance{handle: handle, spec: spec}
	m.runtime[spec.InterfaceID] = inst
	go m.watch(spec.InterfaceID, inst)
	go m.watchPolicy(spec.InterfaceID, inst)
	return nil
}

// launchLocked starts an engine and installs/verifies its policy without
// touching the interfaces row or the running map. A caller can therefore start
// a candidate configuration while the persisted interface still describes the
// previous configuration; if the candidate fails, the previous runtime and
// database row can be restored without ever persisting the failed candidate.
func (m *Manager) launchLocked(ctx context.Context, item Interface, version string) (EngineHandle, EngineSpec, error) {
	if version == "" {
		prepared, err := m.preparedCoreLocked(ctx)
		if err != nil {
			return nil, EngineSpec{}, err
		}
		version = prepared
	}
	if version == "" {
		return nil, EngineSpec{}, ErrCoreNotReady
	}
	if err := m.ensureRuntimeLocked(ctx, version); err != nil {
		return nil, EngineSpec{}, err
	}
	spec, err := m.buildSpec(ctx, item, version)
	if err != nil {
		return nil, EngineSpec{}, err
	}
	if err := m.backend.CheckConflicts(ctx, spec); err != nil {
		return nil, EngineSpec{}, fmt.Errorf("check stale resources: %w", err)
	}
	if err := m.cleanupStaleLocked(ctx, spec); err != nil {
		return nil, EngineSpec{}, fmt.Errorf("clean stale policy: %w", err)
	}
	handle, err := m.backend.StartEngine(ctx, spec)
	if err != nil {
		return nil, EngineSpec{}, err
	}
	if err := m.backend.InstallPolicy(ctx, spec); err != nil {
		m.stopLaunchedLocked(handle, spec)
		return nil, EngineSpec{}, fmt.Errorf("install policy: %w", err)
	}
	if err := m.backend.VerifyPolicy(ctx, spec); err != nil {
		m.stopLaunchedLocked(handle, spec)
		return nil, EngineSpec{}, fmt.Errorf("verify policy: %w", err)
	}
	if !engineHandleAlive(handle) {
		m.stopLaunchedLocked(handle, spec)
		return nil, EngineSpec{}, fmt.Errorf("engine exited before the interface became ready")
	}
	return handle, spec, nil
}

func (m *Manager) stopLaunchedLocked(handle EngineHandle, spec EngineSpec) {
	ctx, cancel := context.WithTimeout(context.Background(), rollbackOperationTimeout)
	defer cancel()
	if handle != nil {
		_ = m.backend.StopEngine(ctx, handle)
	}
	_ = m.cleanupStaleLocked(ctx, spec)
}

func engineHandleAlive(handle EngineHandle) bool {
	if handle == nil {
		return false
	}
	select {
	case <-handle.Done():
		return false
	default:
		return true
	}
}

func (m *Manager) recordStartFailureLocked(ctx context.Context, item Interface, cause error) (Interface, error) {
	failureCtx, cancel := detachedOperationContext(ctx, 5*time.Second)
	defer cancel()
	item.State = StateError
	item.LastError = cause.Error()
	item.UpdatedAt = m.now().UTC()
	_ = m.updateLocked(failureCtx, item)
	return Interface{}, cause
}

func (m *Manager) Stop(ctx context.Context, id string) (Interface, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	item, err := m.get(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return Interface{}, ErrNotFound
	}
	if err != nil {
		return Interface{}, err
	}
	if item.ExitMode == ExitModePolicy {
		return m.setNativeLocked(ctx, item, false, false)
	}
	opCtx, cancel := detachedOperationContext(ctx, runtimeOperationTimeout)
	defer cancel()
	if err := m.stopAndReleaseLocked(opCtx, item); err != nil {
		// If the engine could not be stopped, keep reflecting the previous
		// state. If it did stop and only cleanup failed, the interface is no
		// longer running and must never be shown as running.
		if m.runtime[id] == nil {
			item.State = StateError
			item.LastError = err.Error()
			item.UpdatedAt = m.now().UTC()
			_ = m.updateLocked(opCtx, item)
		}
		return Interface{}, err
	}
	item.State = StateStopped
	item.LastError = ""
	item.UpdatedAt = m.now().UTC()
	if err := m.updateLocked(opCtx, item); err != nil {
		return Interface{}, err
	}
	return item, nil
}

// Restart rebuilds the current configuration with the same exit. It is a
// deliberate stop/start, not a switch, so a failed start leaves the interface
// in the error state rather than restoring the previous engine.
func (m *Manager) Restart(ctx context.Context, id string) (Interface, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.shutdown {
		return Interface{}, ErrBackend
	}
	item, err := m.get(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return Interface{}, ErrNotFound
	}
	if err != nil {
		return Interface{}, err
	}
	if item.ExitMode == ExitModePolicy {
		return m.setNativeLocked(ctx, item, true, true)
	}
	opCtx, cancel := detachedOperationContext(ctx, runtimeOperationTimeout)
	defer cancel()
	if m.runtime[id] != nil {
		if err := m.stopForTransitionLocked(opCtx, item); err != nil {
			if m.runtime[id] != nil {
				return Interface{}, err
			}
			// The engine is stopped; continue and let the launch step rebuild
			// the policy. launchLocked re-checks and cleans stale resources.
		}
	}
	return m.startLocked(opCtx, item)
}

// The old selection stays protected across all policy cleanup, including
// candidate failure and rollback. A failed guard install must not stop it.
func (m *Manager) stopForTransitionLocked(ctx context.Context, item Interface) error {
	inst := m.runtime[item.ID]
	if err := m.backend.ProtectTraffic(ctx, inst.spec); err != nil {
		return fmt.Errorf("protect interface traffic: %w", err)
	}
	err := m.stopRuntimeLocked(ctx, item.ID, item)
	if err != nil && m.runtime[item.ID] != nil && engineHandleAlive(inst.handle) {
		// Stop refused and the original engine is still running.
		if verifyErr := m.backend.VerifyPolicy(ctx, inst.spec); verifyErr != nil {
			return errors.Join(err, verifyErr)
		}
		return errors.Join(err, m.backend.ReleaseTraffic(ctx, item.ID))
	}
	return err
}

// Explicit stop/delete restores the original path even after a failed
// restart or rollback left no runtime instance in memory.
func (m *Manager) stopAndReleaseLocked(ctx context.Context, item Interface) error {
	err := m.stopRuntimeLocked(ctx, item.ID, item)
	if m.runtime[item.ID] != nil {
		return err
	}
	return errors.Join(err, m.backend.ReleaseTraffic(ctx, item.ID))
}

// stopRuntimeLocked stops the engine and removes only TunFlow-owned runtime
// resources. It does not modify the interfaces row.
func (m *Manager) stopRuntimeLocked(ctx context.Context, id string, item Interface) error {
	inst := m.runtime[id]
	if inst == nil {
		return m.cleanupStaleLocked(ctx, m.specForRecord(item))
	}
	// Reuse the live spec. Re-resolving a hostname here would add DNS
	// latency while the transition guard is already blocking traffic.
	inst.stopping = true
	if err := m.backend.StopEngine(ctx, inst.handle); err != nil {
		inst.stopping = false
		return fmt.Errorf("stop engine: %w", err)
	}
	delete(m.runtime, id)
	return m.cleanupStaleLocked(ctx, inst.spec)
}

func (m *Manager) cleanupStaleLocked(ctx context.Context, spec EngineSpec) error {
	if spec.Device == "" {
		spec.Device = deviceName(spec.InterfaceID)
	}
	policyErr := m.backend.RemovePolicy(ctx, spec)
	deviceErr := m.backend.RemoveDevice(ctx, spec)
	return errors.Join(policyErr, deviceErr)
}

func (m *Manager) Delete(ctx context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	item, err := m.get(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if item.ExitMode == ExitModePolicy {
		return m.deleteNativeLocked(ctx, item)
	}
	opCtx, cancel := detachedOperationContext(ctx, runtimeOperationTimeout)
	defer cancel()
	if err := m.stopAndReleaseLocked(opCtx, item); err != nil {
		if m.runtime[id] == nil {
			item.State = StateError
			item.LastError = err.Error()
			item.UpdatedAt = m.now().UTC()
			_ = m.updateLocked(opCtx, item)
		}
		return err
	}
	if _, err := m.db.ExecContext(opCtx, `DELETE FROM interfaces WHERE id = ?`, id); err != nil {
		return fmt.Errorf("interface: delete: %w", err)
	}
	_ = os.RemoveAll(m.interfaceRuntimeDir(id))
	return nil
}

func (m *Manager) Update(ctx context.Context, id string, req UpdateRequest) (Interface, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	old, err := m.get(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return Interface{}, ErrNotFound
	}
	if err != nil {
		return Interface{}, err
	}
	if old.ExitMode == ExitModePolicy {
		return Interface{}, invalid("edit native interfaces through their policy")
	}
	normalized, err := normalizeUpdate(req, old)
	if err != nil {
		return Interface{}, err
	}
	// The runtime map is the authority for whether an engine exists. The
	// persisted state is only the last committed view.
	wasRunning := m.runtime[id] != nil
	next := old
	next.Name = normalized.Name
	next.SourceIP = normalized.SourceIP
	next.ExitMode = normalized.ExitMode
	next.NodeID = normalized.NodeID
	next.NodeName = ""
	if next.ExitMode == ExitModeNode {
		if !wasRunning {
			selectedNode, err := m.requireNode(ctx, next.NodeID)
			if err != nil {
				return Interface{}, err
			}
			next.NodeName = selectedNode.Name
		}
	}
	next.Socks5Host = normalized.Socks5Host
	next.Socks5Port = normalized.Socks5Port
	next.Socks5Username = normalized.Socks5Username
	next.Socks5Password = normalized.Socks5Password
	next.HasCredentials = normalized.Socks5Username != "" || normalized.Socks5Password != ""
	next.UpdatedAt = m.now().UTC()
	if !wasRunning {
		// Editing an errored interface does not release its traffic guard.
		// Leave Stop available until recovery or an explicit stop.
		if old.State != StateError {
			next.State = StateStopped
			next.LastError = ""
		}
		if err := m.updateLocked(ctx, next); err != nil {
			return Interface{}, err
		}
		return next, nil
	}

	// A running switch is destructive once the old engine stops. Detach the
	// database, process and routing work from the HTTP request so closing the
	// browser or cancelling the request cannot strand the interface between
	// configurations. Rollback gets its own independent timeout below.
	opCtx, cancel := detachedOperationContext(ctx, switchOperationTimeout)
	defer cancel()

	guardedNodes := guardNodeIDs(old, next)
	if err := m.acquireNodeGuardsLocked(opCtx, id, guardedNodes); err != nil {
		return Interface{}, err
	}
	defer m.releaseNodeGuards(id, guardedNodes)

	candidate, err := m.exitProbeNode(opCtx, next)
	if err != nil {
		return Interface{}, err
	}
	if next.ExitMode == ExitModeNode {
		next.NodeName = candidate.Name
	}
	if old.ExitMode != next.ExitMode || old.NodeID != next.NodeID ||
		old.Socks5Host != next.Socks5Host || old.Socks5Port != next.Socks5Port ||
		old.Socks5Username != next.Socks5Username || old.Socks5Password != next.Socks5Password {
		// Probe through the actual protocol (including authentication and
		// UDP-based transports) while the old engine is still serving traffic.
		probeCtx, stopProbe := context.WithTimeout(opCtx, exitPreflightTimeout)
		_, probeErr := m.probeNode(probeCtx, m.runtime[id].spec.BinaryPath, candidate, true)
		stopProbe()
		if probeErr != nil {
			return Interface{}, ErrExitUnavailable
		}
	}
	if err := m.stopForTransitionLocked(opCtx, old); err != nil {
		if m.runtime[id] != nil {
			// The engine could not be stopped. Do not touch the persisted
			// configuration; the old runtime is still present.
			return Interface{}, err
		}
		// The engine stopped but cleanup reported an error. Try to put the
		// previous configuration back before telling the caller what happened.
		return m.restorePreviousLocked(old, false, fmt.Errorf("stop previous runtime: %w", err))
	}

	// The candidate is started without changing the interfaces row. While it
	// is being verified the old configuration stays both persisted and
	// node-guarded, so a subscription refresh cannot invalidate the rollback.
	handle, spec, applyErr := m.launchLocked(opCtx, next, next.CoreVersion)
	if applyErr != nil {
		return m.restorePreviousLocked(old, false, applyErr)
	}

	applied := next
	applied.State = StateRunning
	applied.LastError = ""
	applied.CoreVersion = spec.CoreVersion
	applied.Device = spec.Device
	applied.UpdatedAt = m.now().UTC()
	if err := m.updateLocked(opCtx, applied); err != nil {
		m.stopLaunchedLocked(handle, spec)
		return m.restorePreviousLocked(old, false, fmt.Errorf("persist new configuration: %w", err))
	}

	// A process can exit in the small window between verification and the
	// database commit. If it did, undo the committed candidate rather than
	// returning a running interface whose engine is already gone.
	if err := m.finishLaunchLocked(opCtx, handle, spec); err != nil {
		m.stopLaunchedLocked(handle, spec)
		return m.restorePreviousLocked(old, true, err)
	}

	return applied, nil
}

// restorePreviousLocked rebuilds the old configuration after a failed switch.
// persistedCandidate reports whether the candidate had already been committed
// to the interfaces row; in that case the old configuration must be written
// back before starting it.
func (m *Manager) restorePreviousLocked(old Interface, persistedCandidate bool, cause error) (Interface, error) {
	rollbackCtx, cancel := context.WithTimeout(context.Background(), rollbackOperationTimeout)
	defer cancel()

	if persistedCandidate {
		restore := old
		restore.State = StateStopped
		restore.LastError = ""
		restore.UpdatedAt = m.now().UTC()
		if err := m.updateLocked(rollbackCtx, restore); err != nil {
			m.logger.Error("interface switch could not persist previous configuration",
				"interface_id", old.ID, "apply_error", cause, "rollback_error", err)
			return Interface{}, fmt.Errorf("%w: persist previous configuration: %v", ErrRollbackFailed, err)
		}
	}

	if _, err := m.startLocked(rollbackCtx, old); err != nil {
		m.logger.Error("interface switch rollback failed",
			"interface_id", old.ID, "apply_error", cause, "rollback_error", err)
		return Interface{}, fmt.Errorf("%w: %v (new configuration error: %v)", ErrRollbackFailed, err, cause)
	}
	m.logger.Warn("interface switch failed; previous configuration restored",
		"interface_id", old.ID, "apply_error", cause)
	return Interface{}, fmt.Errorf("%w: %v", ErrApplyFailed, cause)
}

func (m *Manager) updateLocked(ctx context.Context, item Interface) error {
	_, err := m.db.ExecContext(ctx, `UPDATE interfaces SET name=?, source_ip=?, exit_mode=?, node_id=?,
		socks5_host=?, socks5_port=?,
		socks5_username=?, socks5_password=?, state=?, last_error=?, core_version=?, device=?, updated_at=?
		WHERE id=?`,
		item.Name, item.SourceIP, item.ExitMode, item.NodeID, item.Socks5Host, item.Socks5Port,
		item.Socks5Username, item.Socks5Password, item.State, item.LastError,
		item.CoreVersion, item.Device, item.UpdatedAt.UTC().Format(timestampLayout), item.ID)
	if err != nil {
		return fmt.Errorf("interface: update: %w", err)
	}
	return nil
}

// Restore starts interfaces that were running before the Controller stopped.
// A failure is persisted as StateError with last_error rather than preventing
// the Controller from serving the rest of the API.
func (m *Manager) Restore(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	// No interface operation can be in flight while the controller starts.
	// Guards left by a crash describe work that is no longer running and must
	// not keep nodes protected forever.
	if _, err := m.db.ExecContext(ctx, `DELETE FROM node_guards`); err != nil {
		return fmt.Errorf("interface: clear stale node guards: %w", err)
	}
	items, err := m.listLocked(ctx)
	if err != nil {
		return err
	}
	for _, item := range items {
		if item.ExitMode == ExitModePolicy {
			p, err := m.policyLocked(ctx, item.ID)
			if err != nil {
				return err
			}
			if p.Enabled {
				_, _ = m.setNativeLocked(ctx, item, true, false)
			}
			continue
		}
		if item.State != StateRunning {
			continue
		}
		_, _ = m.startLocked(ctx, item)
	}
	return nil
}

func (m *Manager) listLocked(ctx context.Context) ([]Interface, error) {
	rows, err := m.db.QueryContext(ctx, `SELECT id, name, source_ip, exit_mode, node_id, socks5_host, socks5_port,
		socks5_username, socks5_password, state, last_error, core_version, device, created_at, updated_at
		FROM interfaces ORDER BY created_at ASC, id ASC`)
	if err != nil {
		return nil, fmt.Errorf("interface: list: %w", err)
	}
	defer rows.Close()
	var result []Interface
	for rows.Next() {
		item, err := scanInterface(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

// Shutdown stops engines and removes TunFlow-owned routing while leaving the
// desired state as running, so a Controller restart restores it.
func (m *Manager) Shutdown(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.shutdown = true
	var errs []error
	for _, e := range m.dedicated {
		if e.handle != nil {
			if err := m.backend.StopEngine(ctx, e.handle); err != nil {
				errs = append(errs, err)
			}
		}
	}
	m.dedicated = nil
	if m.shared.handle != nil {
		if err := m.backend.StopEngine(ctx, m.shared.handle); err != nil {
			errs = append(errs, err)
		}
		m.shared = sharedEngine{}
	}
	for id, inst := range m.runtime {
		inst.stopping = true
		if err := m.backend.StopEngine(ctx, inst.handle); err != nil {
			errs = append(errs, fmt.Errorf("stop %s: %w", id, err))
		}
		if err := m.cleanupStaleLocked(ctx, inst.spec); err != nil {
			errs = append(errs, fmt.Errorf("cleanup %s: %w", id, err))
		}
		delete(m.runtime, id)
	}
	return errors.Join(errs...)
}

func (m *Manager) watch(id string, inst *runtimeInstance) {
	err := inst.handle.Wait()
	m.mu.Lock()
	defer m.mu.Unlock()
	current := m.runtime[id]
	if current != inst || inst.stopping {
		return
	}
	delete(m.runtime, id)
	_ = m.cleanupStaleLocked(context.Background(), inst.spec)
	item, getErr := m.get(context.Background(), id)
	if getErr != nil {
		return
	}
	item.State = StateError
	item.LastError = "engine exited"
	if err != nil {
		item.LastError = fmt.Sprintf("engine exited: %v", err)
	}
	item.UpdatedAt = m.now().UTC()
	_ = m.updateLocked(context.Background(), item)
}

// watchPolicy periodically re-verifies the running TUN and policy. A firewall
// reload can drop the fw4 allow rules while the engine keeps running; the
// watcher repairs the policy or, if that fails, stops showing the interface as
// running.
func (m *Manager) watchPolicy(id string, inst *runtimeInstance) {
	ticker := time.NewTicker(m.policyCheckInterval)
	defer ticker.Stop()
	for {
		select {
		case <-inst.handle.Done():
			return
		case <-ticker.C:
		}
		m.mu.Lock()
		current := m.runtime[id]
		if current != inst || inst.stopping {
			m.mu.Unlock()
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		err := m.reconcilePolicyLocked(ctx, inst)
		if err != nil {
			inst.stopping = true
			delete(m.runtime, id)
			_ = m.backend.StopEngine(context.Background(), inst.handle)
			_ = m.cleanupStaleLocked(context.Background(), inst.spec)
			if item, getErr := m.get(context.Background(), id); getErr == nil {
				item.State = StateError
				item.LastError = "policy verification failed: " + err.Error()
				item.UpdatedAt = m.now().UTC()
				_ = m.updateLocked(context.Background(), item)
			}
		}
		cancel()
		m.mu.Unlock()
	}
}

func (m *Manager) reconcilePolicyLocked(ctx context.Context, inst *runtimeInstance) error {
	if err := m.backend.VerifyPolicy(ctx, inst.spec); err == nil {
		return nil
	}
	if err := m.backend.RepairPolicy(ctx, inst.spec); err != nil {
		return err
	}
	return m.backend.VerifyPolicy(ctx, inst.spec)
}

func (m *Manager) Runtime(ctx context.Context) (RuntimeStatus, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	version, err := m.preparedCoreLocked(ctx)
	if err != nil {
		return RuntimeStatus{}, err
	}
	return m.runtimeStatusLocked(version != "", version), nil
}

func (m *Manager) PrepareCore(ctx context.Context, version string) (RuntimeStatus, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if strings.TrimSpace(version) == "" {
		prepared, err := m.preparedCoreLocked(ctx)
		if err != nil {
			return RuntimeStatus{}, err
		}
		if prepared != "" {
			return m.runtimeStatusLocked(true, prepared), nil
		}
		artifacts, err := m.artifacts.ListArtifacts(ctx)
		if err != nil {
			return RuntimeStatus{}, fmt.Errorf("%w: %v", ErrCoreNotReady, err)
		}
		arch := currentArch()
		for _, artifact := range artifacts {
			if artifact.OS == core.TargetOS && artifact.Arch == arch {
				version = artifact.Version
				break
			}
		}
		if version == "" {
			return RuntimeStatus{}, ErrCoreNotReady
		}
	}
	if err := validateVersion(version); err != nil {
		return RuntimeStatus{}, err
	}
	if err := m.prepareCoreLocked(ctx, version); err != nil {
		return RuntimeStatus{}, err
	}
	return m.runtimeStatusLocked(true, version), nil
}

func (m *Manager) runtimeStatusLocked(ready bool, version string) RuntimeStatus {
	status := RuntimeStatus{Ready: ready, Version: version, Arch: currentArch()}
	if engineHandleAlive(m.shared.handle) && len(m.shared.listeners) > 0 {
		status.Running = true
		status.RunningVersion = m.shared.version
		status.RunningInterfaces = len(m.shared.listeners)
	}
	for _, e := range m.dedicated {
		if engineHandleAlive(e.handle) && len(e.listeners) > 0 {
			status.Running = true
			status.RunningVersion = e.version
			status.RunningInterfaces += len(e.listeners)
		}
	}
	for _, inst := range m.runtime {
		if inst.stopping || !engineHandleAlive(inst.handle) {
			continue
		}
		status.Running = true
		status.RunningInterfaces++
		status.RunningVersion = inst.spec.CoreVersion
	}
	return status
}

func (m *Manager) ensureRuntimeLocked(ctx context.Context, version string) error {
	ready, err := m.preparedCoreVersionLocked(version)
	if err != nil {
		return err
	}
	if ready {
		return nil
	}
	return m.prepareCoreLocked(ctx, version)
}

func (m *Manager) preparedCoreLocked(ctx context.Context) (string, error) {
	if chosen, err := m.pinnedCore(ctx, "core.selected"); err != nil {
		return "", err
	} else if chosen != "" {
		if err = m.ensureRuntimeLocked(ctx, chosen); err != nil {
			return "", err
		}
		return chosen, nil
	}
	root := filepath.Join(m.runtimeDir, "cores")
	entries, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	arch := currentArch()
	var best string
	var bestTime time.Time
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		version := entry.Name()
		if validateVersion(version) != nil {
			continue
		}
		ready, err := m.preparedCoreVersionLocked(version)
		if err != nil || !ready {
			continue
		}
		marker, err := m.readReadyMarker(version)
		if err != nil || marker.Arch != arch {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		if best == "" || info.ModTime().After(bestTime) {
			best = version
			bestTime = info.ModTime()
		}
	}
	return best, nil
}

func (m *Manager) preparedCoreVersionLocked(version string) (bool, error) {
	marker, err := m.readReadyMarker(version)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	if marker.Version != version || marker.Arch != currentArch() {
		return false, nil
	}
	if _, err := os.Stat(m.coreBinaryPath(version)); err != nil {
		return false, nil
	}
	return true, nil
}

func (m *Manager) readReadyMarker(version string) (readyMarker, error) {
	data, err := os.ReadFile(m.readyMarkerPath(version))
	if err != nil {
		return readyMarker{}, err
	}
	var marker readyMarker
	if err := json.Unmarshal(data, &marker); err != nil {
		return readyMarker{}, err
	}
	return marker, nil
}

func (m *Manager) prepareCoreLocked(ctx context.Context, version string) error {
	dir := m.coreRuntimeDir(version)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("%w: create runtime directory: %v", ErrBackend, err)
	}
	if ready, err := m.preparedCoreVersionLocked(version); err == nil && ready {
		return nil
	}
	arch := currentArch()
	if arch != core.ArchAMD64 && arch != core.ArchARM64 {
		return fmt.Errorf("%w: unsupported architecture %s", ErrCoreNotReady, arch)
	}
	sourcePath, _, err := m.artifacts.VerifiedArtifactPath(ctx, version, arch)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrCoreNotReady, err)
	}
	free, err := m.backend.FreeBytes(dir)
	if err != nil {
		return fmt.Errorf("%w: check free space: %v", ErrBackend, err)
	}
	if free < requiredRuntimeFreeBytes {
		return fmt.Errorf("%w: insufficient runtime space", ErrBackend)
	}

	source, err := os.Open(sourcePath)
	if err != nil {
		return fmt.Errorf("%w: open verified archive: %v", ErrBackend, err)
	}
	defer source.Close()
	reader, err := gzip.NewReader(source)
	if err != nil {
		return fmt.Errorf("%w: open gzip stream: %v", ErrBackend, err)
	}
	defer reader.Close()

	temp, err := os.CreateTemp(dir, "mihomo-*.tmp")
	if err != nil {
		return fmt.Errorf("%w: create runtime file: %v", ErrBackend, err)
	}
	tempPath := temp.Name()
	success := false
	defer func() {
		if !success {
			_ = temp.Close()
			_ = os.Remove(tempPath)
		}
	}()
	written, err := io.Copy(temp, io.LimitReader(reader, maxCoreBinaryBytes+1))
	if err != nil {
		return fmt.Errorf("%w: decompress core: %v", ErrBackend, err)
	}
	if written <= 0 || written > maxCoreBinaryBytes {
		return fmt.Errorf("%w: core binary size is outside the allowed limit", ErrBackend)
	}
	if err := temp.Sync(); err != nil {
		return fmt.Errorf("%w: sync core: %v", ErrBackend, err)
	}
	if err := temp.Chmod(0o700); err != nil {
		return fmt.Errorf("%w: chmod core: %v", ErrBackend, err)
	}
	if err := temp.Close(); err != nil {
		return fmt.Errorf("%w: close core: %v", ErrBackend, err)
	}
	verifyCtx, cancel := context.WithTimeout(ctx, runtimeVerifyTimeout)
	err = m.backend.VerifyCore(verifyCtx, tempPath, version)
	cancel()
	if err != nil {
		return fmt.Errorf("%w: verify core version: %v", ErrBackend, err)
	}
	binaryPath := m.coreBinaryPath(version)
	_ = os.Remove(binaryPath)
	if err := os.Rename(tempPath, binaryPath); err != nil {
		return fmt.Errorf("%w: activate core binary: %v", ErrBackend, err)
	}
	if err := os.Chmod(binaryPath, 0o700); err != nil {
		return fmt.Errorf("%w: chmod core binary: %v", ErrBackend, err)
	}
	marker, _ := json.Marshal(readyMarker{Version: version, Arch: arch})
	markerTemp := filepath.Join(dir, "ready.tmp")
	if err := os.WriteFile(markerTemp, marker, 0o600); err != nil {
		return fmt.Errorf("%w: write runtime marker: %v", ErrBackend, err)
	}
	if err := os.Rename(markerTemp, m.readyMarkerPath(version)); err != nil {
		return fmt.Errorf("%w: activate runtime marker: %v", ErrBackend, err)
	}
	success = true
	return nil
}

func (m *Manager) coreRuntimeDir(version string) string {
	return filepath.Join(m.runtimeDir, "cores", version)
}

func (m *Manager) coreBinaryPath(version string) string {
	return filepath.Join(m.coreRuntimeDir(version), "mihomo")
}

func (m *Manager) readyMarkerPath(version string) string {
	return filepath.Join(m.coreRuntimeDir(version), "ready")
}

func (m *Manager) interfaceRuntimeDir(id string) string {
	return filepath.Join(m.runtimeDir, "interfaces", id)
}

func (m *Manager) buildSpec(ctx context.Context, item Interface, version string) (EngineSpec, error) {
	if err := os.MkdirAll(m.interfaceRuntimeDir(item.ID), 0o700); err != nil {
		return EngineSpec{}, fmt.Errorf("%w: create interface runtime directory: %v", ErrBackend, err)
	}
	host := item.Socks5Host
	var (
		nodeID     string
		nodeConfig map[string]any
	)
	if item.ExitMode == ExitModeNode {
		node, err := m.requireNode(ctx, item.NodeID)
		if err != nil {
			return EngineSpec{}, err
		}
		nodeID = node.ID
		host = node.Server
		nodeConfig = make(map[string]any, len(node.Config))
		for key, value := range node.Config {
			nodeConfig[key] = value
		}
	}
	excludes, err := collectExcludeCIDRs(item.SourceIP, host)
	if err != nil {
		return EngineSpec{}, err
	}
	dir := m.interfaceRuntimeDir(item.ID)
	spec := EngineSpec{
		InterfaceID: item.ID, Name: item.Name, Device: item.Device,
		ExitMode: item.ExitMode, NodeID: nodeID, NodeConfig: nodeConfig,
		SourceIP: item.SourceIP, Socks5Host: item.Socks5Host, Socks5Port: item.Socks5Port,
		Username: item.Socks5Username, Password: item.Socks5Password,
		CoreVersion: version, BinaryPath: m.coreBinaryPath(version),
		RuntimeDir: dir, ConfigPath: filepath.Join(dir, "config.yaml"),
		LogPath: filepath.Join(dir, "engine.log"),
		Table:   mvpTable, Mark: mvpMark, RulePref: mvpRulePref, Mask: mvpMark,
		ExcludeCIDRs: excludes,
	}
	if err := writeEngineConfig(spec); err != nil {
		return EngineSpec{}, err
	}
	return spec, nil
}

func (m *Manager) specForRecord(item Interface) EngineSpec {
	excludes, _ := collectExcludeCIDRs(item.SourceIP, item.Socks5Host)
	version := item.CoreVersion
	dir := m.interfaceRuntimeDir(item.ID)
	return EngineSpec{
		InterfaceID: item.ID, Name: item.Name, Device: item.Device,
		ExitMode: item.ExitMode, NodeID: item.NodeID,
		SourceIP: item.SourceIP, Socks5Host: item.Socks5Host, Socks5Port: item.Socks5Port,
		Username: item.Socks5Username, Password: item.Socks5Password,
		CoreVersion: version, BinaryPath: m.coreBinaryPath(version),
		RuntimeDir: dir, ConfigPath: filepath.Join(dir, "config.yaml"),
		LogPath: filepath.Join(dir, "engine.log"),
		Table:   mvpTable, Mark: mvpMark, RulePref: mvpRulePref, Mask: mvpMark,
		ExcludeCIDRs: excludes,
	}
}

func newInterfaceID() (string, error) {
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("interface: generate id: %w", err)
	}
	return "if_" + hex.EncodeToString(raw[:]), nil
}

func deviceName(id string) string {
	short := strings.TrimPrefix(id, "if_")
	if len(short) > 8 {
		short = short[:8]
	}
	if short == "" {
		short = "0000"
	}
	return "tf" + short
}

func collectExcludeCIDRs(sourceIP, socks5Host string) ([]string, error) {
	seen := make(map[string]bool)
	var result []string
	add := func(cidr string) {
		cidr = strings.TrimSpace(cidr)
		if cidr == "" || seen[cidr] {
			return
		}
		if _, _, err := net.ParseCIDR(cidr); err != nil {
			return
		}
		seen[cidr] = true
		result = append(result, cidr)
	}
	for _, cidr := range []string{
		"0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8",
		"169.254.0.0/16", "172.16.0.0/12", "192.168.0.0/16",
		"198.18.0.0/30", "224.0.0.0/4", "240.0.0.0/4", "255.255.255.255/32",
	} {
		add(cidr)
	}
	if addrs, err := net.InterfaceAddrs(); err == nil {
		for _, addr := range addrs {
			ipNet, ok := addr.(*net.IPNet)
			if !ok {
				continue
			}
			if ip4 := ipNet.IP.To4(); ip4 != nil {
				add(ip4.String() + "/32")
			}
		}
	}
	if ip := net.ParseIP(socks5Host).To4(); ip != nil {
		add(ip.String() + "/32")
	} else {
		lookupCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		ips, err := net.DefaultResolver.LookupIP(lookupCtx, "ip4", socks5Host)
		cancel()
		if err == nil {
			for _, found := range ips {
				if ip4 := found.To4(); ip4 != nil {
					add(ip4.String() + "/32")
				}
			}
		}
	}
	_ = sourceIP
	return result, nil
}
