package iface

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"time"
)

type CoreSelection struct {
	Selected string            `json:"selected"`
	Previous string            `json:"previous"`
	Running  map[string]string `json:"running"`
}

func (m *Manager) pinnedCore(ctx context.Context, key string) (string, error) {
	var v string
	err := m.db.QueryRowContext(ctx, "SELECT value FROM settings WHERE key=?", key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil || (v != "" && validateVersion(v) != nil) {
		return "", ErrBackend
	}
	return v, nil
}

func (m *Manager) selectionLocked(ctx context.Context) (CoreSelection, error) {
	state := CoreSelection{Running: map[string]string{}}
	var err error
	state.Selected, err = m.preparedCoreLocked(ctx)
	if err != nil {
		return state, err
	}
	state.Previous, err = m.pinnedCore(ctx, "core.previous")
	for _, e := range m.engines() {
		for id := range e.listeners {
			if e.active(id) {
				state.Running[id] = e.version
			}
		}
	}
	for id, inst := range m.runtime {
		if engineHandleAlive(inst.handle) {
			state.Running[id] = inst.spec.CoreVersion
		}
	}
	return state, err
}

func (m *Manager) CoreSelection(ctx context.Context) (CoreSelection, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.selectionLocked(ctx)
}

// ActivateCore checks every running native listener before disrupting any
// engine. External traffic steering stays with the OpenWrt administrator.
func (m *Manager) ActivateCore(ctx context.Context, version string, rollback bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.shutdown || len(m.runtime) > 0 {
		return ErrIsolationChange
	}
	current, err := m.selectionLocked(ctx)
	if err != nil {
		return err
	}
	if rollback {
		version = current.Previous
	}
	if validateVersion(version) != nil {
		return ErrCoreNotReady
	}
	old := current.Selected
	for _, v := range current.Running {
		if v != version && (old == version || old == "") {
			old = v
		}
	}
	// A failed prepare must not change the old implicit mtime selection.
	if _, err = m.db.ExecContext(ctx, "INSERT OR IGNORE INTO settings(key,value,updated_at) VALUES('core.selected',?,?)", current.Selected, m.now().UTC().Format(timestampLayout)); err != nil {
		return ErrBackend
	}
	if _, _, err = m.artifacts.VerifiedArtifactPath(ctx, version, currentArch()); err != nil {
		return ErrCoreNotReady
	}
	if err = m.prepareCoreLocked(ctx, version); err != nil {
		return err
	}
	binary := m.coreBinaryPath(version)
	if m.backend.VerifyCore(ctx, binary, version) != nil {
		return ErrCoreNotReady
	}
	type change struct {
		e   *sharedEngine
		old string
	}
	var changes []change
	for _, e := range m.engines() {
		if len(e.listeners) == 0 || e.version == version {
			continue
		}
		if !engineHandleAlive(e.handle) {
			return ErrNativeNotReady
		}
		data, err := m.engineConfig(ctx, e, e.listeners)
		if err != nil {
			return err
		}
		path, err := checkedCandidate(ctx, data, m.interfaceRuntimeDir("shared"+e.key), binary)
		if err != nil {
			return err
		}
		os.Remove(path)
		changes = append(changes, change{e, e.version})
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	op, cancel := context.WithTimeout(context.WithoutCancel(ctx), 120*time.Second)
	defer cancel()
	restart := func(c context.Context, e *sharedEngine, v string) error {
		var touched bool
		if err := m.loadShared(c, e, nil, e.listeners, &touched); err != nil {
			return err
		}
		e.version = v
		return m.loadShared(c, e, e.listeners, e.listeners, &touched)
	}
	restore := func(n int) error {
		result := ErrApplyFailed
		for i := n - 1; i >= 0; i-- {
			x := changes[i]
			rc, done := context.WithTimeout(context.Background(), 30*time.Second)
			if restart(rc, x.e, x.old) != nil {
				m.failSharedLocked(x.e, "core_rollback_failed")
				result = ErrRollbackFailed
			}
			done()
		}
		return result
	}
	for i, x := range changes {
		if restart(op, x.e, version) != nil {
			return restore(i + 1)
		}
	}
	if old == version {
		old = current.Previous
	}
	commit := func() error {
		tx, err := m.db.BeginTx(op, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		for key, value := range map[string]string{"core.selected": version, "core.previous": old} {
			if _, err = tx.ExecContext(op, "INSERT OR REPLACE INTO settings(key,value,updated_at) VALUES(?,?,?)", key, value, m.now().UTC().Format(timestampLayout)); err != nil {
				return err
			}
		}
		if _, err = tx.ExecContext(op, "UPDATE interfaces SET core_version=?", version); err != nil {
			return err
		}
		for _, e := range m.engines() {
			if len(e.listeners) > 0 && !engineHandleAlive(e.handle) {
				return ErrNativeNotReady
			}
		}
		return tx.Commit()
	}
	if commit() != nil {
		return restore(len(changes))
	}
	return nil
}
