//go:build linux

package iface

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type linuxBackend struct{}

var fw4RuleHandlePattern = regexp.MustCompile(`comment "tunflow".*handle ([0-9]+)`)

func newPlatformBackend() Backend { return linuxBackend{} }

type processHandle struct {
	cmd  *exec.Cmd
	done chan struct{}
	err  error
}

func (h *processHandle) Done() <-chan struct{} { return h.done }
func (h *processHandle) Wait() error {
	<-h.done
	return h.err
}

func (b linuxBackend) FreeBytes(path string) (uint64, error) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(path, &stat); err != nil {
		return 0, err
	}
	return uint64(stat.Bavail) * uint64(stat.Bsize), nil
}

// CheckConflicts refuses to start when a same-named TUN, nft table, ip rule or
// routing-table entry cannot be proven to belong to this TunFlow interface.
// Resources with TunFlow's ownership markers are stale leftovers and are
// handled by the subsequent cleanup step.
func (b linuxBackend) CheckConflicts(ctx context.Context, spec EngineSpec) error {
	if out, err := runCommand(ctx, "ip", "-d", "link", "show", "dev", spec.Device); err == nil {
		if !strings.Contains(out, tunAliasPrefix+spec.InterfaceID) {
			return fmt.Errorf("TUN device %s exists but is not owned by TunFlow", spec.Device)
		}
	}
	if out, err := runCommand(ctx, "nft", "list", "table", "inet", "tunflow"); err == nil {
		if !nftTableOwned(out) {
			return fmt.Errorf("nft table inet tunflow exists but is not owned by TunFlow")
		}
	}
	ruleOut, err := runCommand(ctx, "ip", "-4", "rule", "show")
	if err != nil {
		return fmt.Errorf("inspect policy rules: %w", err)
	}
	for _, line := range strings.Split(ruleOut, "\n") {
		if ruleLineConflicts(line, spec) && !ruleLineOwned(line, spec) {
			return fmt.Errorf("conflicting policy rule: %s", strings.TrimSpace(line))
		}
	}
	routeOut, err := runCommand(ctx, "ip", "-4", "route", "show", "table", fmt.Sprintf("%d", spec.Table))
	if err != nil {
		return fmt.Errorf("inspect routing table: %w", err)
	}
	for _, line := range strings.Split(routeOut, "\n") {
		if strings.TrimSpace(line) != "" && !routeLineOwned(line, spec) {
			return fmt.Errorf("conflicting route in table %d: %s", spec.Table, strings.TrimSpace(line))
		}
	}
	return nil
}

func (b linuxBackend) VerifyCore(ctx context.Context, binaryPath, version string) error {
	verifyCtx, cancel := context.WithTimeout(ctx, runtimeVerifyTimeout)
	defer cancel()
	cmd := exec.CommandContext(verifyCtx, binaryPath, "-v")
	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("mihomo -v failed: %w", err)
	}
	text := string(output)
	want := strings.TrimPrefix(version, "v")
	if !strings.Contains(text, "Mihomo") || (!strings.Contains(text, version) && !strings.Contains(text, want)) {
		return fmt.Errorf("mihomo -v did not report the expected version")
	}
	return nil
}

func (b linuxBackend) StartEngine(ctx context.Context, spec EngineSpec) (EngineHandle, error) {
	logFile, err := os.OpenFile(spec.LogPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open engine log: %w", err)
	}
	cmd := exec.Command(spec.BinaryPath, "-d", spec.RuntimeDir, "-f", spec.ConfigPath)
	cmd.Dir = spec.RuntimeDir
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGTERM}
	if err := cmd.Start(); err != nil {
		_ = logFile.Close()
		return nil, fmt.Errorf("start engine: %w", err)
	}
	_ = logFile.Close()
	handle := &processHandle{cmd: cmd, done: make(chan struct{})}
	go func() {
		handle.err = cmd.Wait()
		close(handle.done)
	}()

	timer := time.NewTimer(engineStartupTimeout)
	defer timer.Stop()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-handle.Done():
			b.cleanupFailedStart(spec.Device)
			return nil, fmt.Errorf("engine exited before the TUN device was ready: %v", handle.Wait())
		case <-ctx.Done():
			b.stopProcess(handle)
			b.cleanupFailedStart(spec.Device)
			return nil, ctx.Err()
		case <-timer.C:
			b.stopProcess(handle)
			b.cleanupFailedStart(spec.Device)
			return nil, fmt.Errorf("TUN device %s did not appear in time", spec.Device)
		case <-ticker.C:
			if iface, err := net.InterfaceByName(spec.Device); err == nil && iface.Flags&net.FlagUp != 0 {
				if _, err := runCommand(ctx, "ip", "link", "set", "dev", spec.Device, "alias", tunAliasPrefix+spec.InterfaceID); err != nil {
					b.stopProcess(handle)
					b.cleanupFailedStart(spec.Device)
					return nil, fmt.Errorf("mark TUN device ownership: %w", err)
				}
				return handle, nil
			}
		}
	}
}

func (b linuxBackend) cleanupFailedStart(device string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, _ = runCommand(ctx, "ip", "link", "delete", "dev", device)
}

func (b linuxBackend) stopProcess(handle *processHandle) {
	if handle == nil || handle.cmd == nil || handle.cmd.Process == nil {
		return
	}
	_ = handle.cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-handle.Done():
	case <-time.After(5 * time.Second):
		_ = handle.cmd.Process.Kill()
		<-handle.Done()
	}
}

func (b linuxBackend) StopEngine(ctx context.Context, handle EngineHandle) error {
	if handle == nil {
		return nil
	}
	ph, ok := handle.(*processHandle)
	if !ok {
		return fmt.Errorf("unexpected engine handle type")
	}
	b.stopProcess(ph)
	return nil
}

var runNetCommand = runCommandImpl

func runCommand(ctx context.Context, name string, args ...string) (string, error) {
	return runNetCommand(ctx, name, args...)
}

func runCommandImpl(ctx context.Context, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	var output bytes.Buffer
	cmd.Stdout = &output
	cmd.Stderr = &output
	if err := cmd.Run(); err != nil {
		text := strings.TrimSpace(output.String())
		if len(text) > 512 {
			text = text[:512]
		}
		if text != "" {
			return output.String(), fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, text)
		}
		return output.String(), fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
	}
	return output.String(), nil
}

func (b linuxBackend) policyFile(spec EngineSpec) string {
	var rules strings.Builder
	rules.WriteString("table inet tunflow {\n")
	rules.WriteString("  chain prerouting {\n")
	rules.WriteString("    type filter hook prerouting priority mangle; policy accept;\n")
	rules.WriteString("    meta nfproto != ipv4 return\n")
	rules.WriteString("    ip saddr != " + spec.SourceIP + " return\n")
	if len(spec.ExcludeCIDRs) > 0 {
		rules.WriteString("    ip daddr { " + strings.Join(spec.ExcludeCIDRs, ", ") + " } return\n")
	}
	rules.WriteString("    ip protocol != tcp return\n")
	rules.WriteString("    tcp dport 53 return\n")
	rules.WriteString("    meta mark set meta mark | 0x1001 comment \"tunflow\"\n")
	rules.WriteString("  }\n")
	rules.WriteString("}\n")
	return rules.String()
}

func nftTableOwned(output string) bool {
	return strings.Contains(output, `comment "tunflow"`)
}

func ruleLineOwned(line string, spec EngineSpec) bool {
	trimmed := strings.TrimSpace(line)
	return strings.HasPrefix(trimmed, fmt.Sprintf("%d:", spec.RulePref)) &&
		strings.Contains(trimmed, "fwmark 0x1001") &&
		strings.Contains(trimmed, fmt.Sprintf("lookup %d", spec.Table))
}

func ruleLineConflicts(line string, spec EngineSpec) bool {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return false
	}
	return strings.HasPrefix(trimmed, fmt.Sprintf("%d:", spec.RulePref)) ||
		strings.Contains(trimmed, "fwmark 0x1001") ||
		strings.Contains(trimmed, fmt.Sprintf("lookup %d", spec.Table))
}

func hasOwnedRuleLine(output string, spec EngineSpec) bool {
	for _, line := range strings.Split(output, "\n") {
		if ruleLineOwned(line, spec) {
			return true
		}
	}
	return false
}

func routeLineOwned(line string, spec EngineSpec) bool {
	trimmed := strings.TrimSpace(line)
	return strings.HasPrefix(trimmed, "default ") &&
		strings.Contains(trimmed, " dev "+spec.Device)
}

func hasOwnedRouteLine(output string, spec EngineSpec) bool {
	for _, line := range strings.Split(output, "\n") {
		if routeLineOwned(line, spec) {
			return true
		}
	}
	return false
}

func (b linuxBackend) InstallPolicy(ctx context.Context, spec EngineSpec) error {
	// Clear stale TunFlow-owned state before installing this revision.
	_ = b.RemovePolicy(ctx, spec)
	policyPath := spec.RuntimeDir + "/policy.nft"
	if err := os.WriteFile(policyPath, []byte(b.policyFile(spec)), 0o600); err != nil {
		return fmt.Errorf("write policy: %w", err)
	}
	defer os.Remove(policyPath)
	if _, err := runCommand(ctx, "nft", "-f", policyPath); err != nil {
		return fmt.Errorf("load nft policy: %w", err)
	}
	if err := b.ensureFw4Allow(ctx, spec); err != nil {
		_ = b.RemovePolicy(ctx, spec)
		return fmt.Errorf("allow fw4 forwarding: %w", err)
	}
	if _, err := runCommand(ctx, "ip", "-4", "rule", "add", "fwmark", "0x1001/0x1001", "lookup", fmt.Sprintf("%d", spec.Table), "pref", fmt.Sprintf("%d", spec.RulePref)); err != nil {
		_ = b.RemovePolicy(ctx, spec)
		return fmt.Errorf("add policy rule: %w", err)
	}
	if _, err := runCommand(ctx, "ip", "-4", "route", "replace", "default", "dev", spec.Device, "table", fmt.Sprintf("%d", spec.Table), "proto", fmt.Sprintf("%d", routeProto)); err != nil {
		_ = b.RemovePolicy(ctx, spec)
		return fmt.Errorf("add policy route: %w", err)
	}
	return nil
}

func (b linuxBackend) VerifyPolicy(ctx context.Context, spec EngineSpec) error {
	linkOut, err := runCommand(ctx, "ip", "-d", "link", "show", "dev", spec.Device)
	if err != nil {
		return fmt.Errorf("TUN device %s is not present: %w", spec.Device, err)
	}
	if !strings.Contains(linkOut, "UP") {
		return fmt.Errorf("TUN device %s is not up", spec.Device)
	}
	if !strings.Contains(linkOut, tunAliasPrefix+spec.InterfaceID) {
		return fmt.Errorf("TUN device %s is not owned by this interface", spec.Device)
	}
	ruleOut, err := runCommand(ctx, "ip", "-4", "rule", "show")
	if err != nil {
		return fmt.Errorf("read policy rules: %w", err)
	}
	if !hasOwnedRuleLine(ruleOut, spec) {
		return fmt.Errorf("TunFlow policy rule is missing")
	}
	routeOut, err := runCommand(ctx, "ip", "-4", "route", "show", "table", fmt.Sprintf("%d", spec.Table))
	if err != nil {
		return fmt.Errorf("read policy route: %w", err)
	}
	if !hasOwnedRouteLine(routeOut, spec) {
		return fmt.Errorf("TunFlow policy route is missing")
	}
	nftOut, err := runCommand(ctx, "nft", "list", "table", "inet", "tunflow")
	if err != nil {
		return fmt.Errorf("read nft policy: %w", err)
	}
	if !strings.Contains(nftOut, "meta mark set") || !strings.Contains(nftOut, spec.SourceIP) || !nftTableOwned(nftOut) {
		return fmt.Errorf("TunFlow nft policy is incomplete")
	}
	for _, chain := range []string{"forward", "input"} {
		chainOut, err := runCommand(ctx, "nft", "list", "chain", "inet", "fw4", chain)
		if err != nil {
			continue
		}
		if !strings.Contains(chainOut, `comment "tunflow"`) {
			return fmt.Errorf("fw4 %s allow rule is missing", chain)
		}
		if chain == "input" && (!strings.Contains(chainOut, tunPeerIP) || !strings.Contains(chainOut, tunLocalIP)) {
			return fmt.Errorf("fw4 input allow rule is incomplete")
		}
	}
	return nil
}

func (b linuxBackend) ensureFw4Allow(ctx context.Context, spec EngineSpec) error {
	if _, err := runCommand(ctx, "nft", "list", "table", "inet", "fw4"); err != nil {
		return nil // firewall4 is not the active firewall on this host
	}
	if err := b.removeFw4Rules(ctx); err != nil {
		return err
	}
	_, err := runCommand(ctx, "nft", "insert", "rule", "inet", "fw4", "forward",
		"ip", "saddr", spec.SourceIP,
		"oifname", spec.Device,
		"ip", "protocol", "tcp", "accept",
		"comment", "tunflow")
	if err != nil {
		return err
	}
	_, err = runCommand(ctx, "nft", "insert", "rule", "inet", "fw4", "input",
		"iifname", spec.Device,
		"ip", "saddr", tunPeerIP,
		"ip", "daddr", tunLocalIP,
		"ip", "protocol", "tcp", "accept",
		"comment", "tunflow")
	return err
}

func (b linuxBackend) removeFw4Rules(ctx context.Context) error {
	var errs []string
	for _, chain := range []string{"forward", "input"} {
		out, err := runCommand(ctx, "nft", "-a", "list", "chain", "inet", "fw4", chain)
		if err != nil {
			continue // no fw4 chain
		}
		matches := fw4RuleHandlePattern.FindAllStringSubmatch(out, -1)
		for _, match := range matches {
			handle, err := strconv.Atoi(match[1])
			if err != nil {
				continue
			}
			if _, err := runCommand(ctx, "nft", "delete", "rule", "inet", "fw4", chain, "handle", strconv.Itoa(handle)); err != nil {
				errs = append(errs, err.Error())
			}
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("remove fw4 allow rule: %s", strings.Join(errs, "; "))
	}
	return nil
}

func (b linuxBackend) RemovePolicy(ctx context.Context, spec EngineSpec) error {
	var errs []string
	if tableOut, err := runCommand(ctx, "nft", "list", "table", "inet", "tunflow"); err == nil {
		if !nftTableOwned(tableOut) {
			errs = append(errs, "nft table inet tunflow is not TunFlow-owned and was left untouched")
		} else if _, err := runCommand(ctx, "nft", "delete", "table", "inet", "tunflow"); err != nil {
			errs = append(errs, err.Error())
		}
	}
	if err := b.removeFw4Rules(ctx); err != nil {
		errs = append(errs, err.Error())
	}
	_, _ = runCommand(ctx, "ip", "-4", "rule", "del", "fwmark", "0x1001/0x1001", "lookup", fmt.Sprintf("%d", spec.Table), "pref", fmt.Sprintf("%d", spec.RulePref))
	_, _ = runCommand(ctx, "ip", "-4", "route", "del", "default", "dev", spec.Device, "table", fmt.Sprintf("%d", spec.Table))

	if ruleOut, err := runCommand(ctx, "ip", "-4", "rule", "show"); err == nil && hasOwnedRuleLine(ruleOut, spec) {
		errs = append(errs, "policy rule still present")
	}
	if routeOut, err := runCommand(ctx, "ip", "-4", "route", "show", "table", fmt.Sprintf("%d", spec.Table)); err == nil && hasOwnedRouteLine(routeOut, spec) {
		errs = append(errs, "TunFlow policy route still present")
	}
	if tableOut, err := runCommand(ctx, "nft", "list", "table", "inet", "tunflow"); err == nil && nftTableOwned(tableOut) {
		errs = append(errs, "nft table still present")
	}
	for _, chain := range []string{"forward", "input"} {
		if fw4Out, err := runCommand(ctx, "nft", "list", "chain", "inet", "fw4", chain); err == nil &&
			strings.Contains(fw4Out, `comment "tunflow"`) {
			errs = append(errs, "fw4 "+chain+" allow rule still present")
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("cleanup policy: %s", strings.Join(errs, "; "))
	}
	return nil
}

func (b linuxBackend) RemoveDevice(ctx context.Context, spec EngineSpec) error {
	if spec.Device == "" {
		return nil
	}
	out, err := runCommand(ctx, "ip", "-d", "link", "show", "dev", spec.Device)
	if err != nil {
		return nil
	}
	if !strings.Contains(out, tunAliasPrefix+spec.InterfaceID) {
		return fmt.Errorf("TUN device %s exists but is not owned by TunFlow", spec.Device)
	}
	if _, err := runCommand(ctx, "ip", "link", "delete", "dev", spec.Device); err != nil {
		return fmt.Errorf("remove TUN device %s: %w", spec.Device, err)
	}
	return nil
}
