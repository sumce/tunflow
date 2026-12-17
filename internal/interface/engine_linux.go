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
			return nil, fmt.Errorf("engine exited before the TUN device was ready: %v", handle.Wait())
		case <-ctx.Done():
			b.stopProcess(handle)
			return nil, ctx.Err()
		case <-timer.C:
			b.stopProcess(handle)
			return nil, fmt.Errorf("TUN device %s did not appear in time", spec.Device)
		case <-ticker.C:
			if iface, err := net.InterfaceByName(spec.Device); err == nil && iface.Flags&net.FlagUp != 0 {
				return handle, nil
			}
		}
	}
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

func runCommand(ctx context.Context, name string, args ...string) (string, error) {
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
	rules.WriteString("    meta mark set meta mark | 0x1001\n")
	rules.WriteString("  }\n")
	rules.WriteString("}\n")
	return rules.String()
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
	if _, err := runCommand(ctx, "ip", "-4", "route", "replace", "default", "dev", spec.Device, "table", fmt.Sprintf("%d", spec.Table)); err != nil {
		_ = b.RemovePolicy(ctx, spec)
		return fmt.Errorf("add policy route: %w", err)
	}
	return nil
}

func (b linuxBackend) VerifyPolicy(ctx context.Context, spec EngineSpec) error {
	linkOut, err := runCommand(ctx, "ip", "link", "show", "dev", spec.Device)
	if err != nil {
		return fmt.Errorf("TUN device %s is not present: %w", spec.Device, err)
	}
	if !strings.Contains(linkOut, "UP") {
		return fmt.Errorf("TUN device %s is not up", spec.Device)
	}
	ruleOut, err := runCommand(ctx, "ip", "-4", "rule", "show")
	if err != nil {
		return fmt.Errorf("read policy rules: %w", err)
	}
	if !strings.Contains(ruleOut, "fwmark 0x1001") || !strings.Contains(ruleOut, fmt.Sprintf("lookup %d", spec.Table)) {
		return fmt.Errorf("TunFlow policy rule is missing")
	}
	routeOut, err := runCommand(ctx, "ip", "-4", "route", "show", "table", fmt.Sprintf("%d", spec.Table))
	if err != nil {
		return fmt.Errorf("read policy route: %w", err)
	}
	if !strings.Contains(routeOut, "default") || !strings.Contains(routeOut, "dev "+spec.Device) {
		return fmt.Errorf("TunFlow policy route is missing")
	}
	nftOut, err := runCommand(ctx, "nft", "list", "table", "inet", "tunflow")
	if err != nil {
		return fmt.Errorf("read nft policy: %w", err)
	}
	if !strings.Contains(nftOut, "meta mark set") || !strings.Contains(nftOut, spec.SourceIP) {
		return fmt.Errorf("TunFlow nft policy is incomplete")
	}
	if fw4Out, err := runCommand(ctx, "nft", "list", "chain", "inet", "fw4", "forward"); err == nil {
		if !strings.Contains(fw4Out, `comment "tunflow"`) {
			return fmt.Errorf("fw4 forwarding allow rule is missing")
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
	return nil
}

func (b linuxBackend) removeFw4Rules(ctx context.Context) error {
	out, err := runCommand(ctx, "nft", "-a", "list", "chain", "inet", "fw4", "forward")
	if err != nil {
		return nil // no fw4 forward chain
	}
	matches := fw4RuleHandlePattern.FindAllStringSubmatch(out, -1)
	var errs []string
	for _, match := range matches {
		handle, err := strconv.Atoi(match[1])
		if err != nil {
			continue
		}
		if _, err := runCommand(ctx, "nft", "delete", "rule", "inet", "fw4", "forward", "handle", strconv.Itoa(handle)); err != nil {
			errs = append(errs, err.Error())
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("remove fw4 allow rule: %s", strings.Join(errs, "; "))
	}
	return nil
}

func (b linuxBackend) RemovePolicy(ctx context.Context, spec EngineSpec) error {
	_, _ = runCommand(ctx, "nft", "delete", "table", "inet", "tunflow")
	for _, handle := range b.fw4RuleHandles(ctx) {
		_, _ = runCommand(ctx, "nft", "delete", "rule", "inet", "fw4", "forward", "handle", handle)
	}
	_, _ = runCommand(ctx, "ip", "-4", "rule", "del", "fwmark", "0x1001/0x1001", "lookup", fmt.Sprintf("%d", spec.Table), "pref", fmt.Sprintf("%d", spec.RulePref))
	_, _ = runCommand(ctx, "ip", "-4", "route", "flush", "table", fmt.Sprintf("%d", spec.Table))

	var errs []string
	if ruleOut, err := runCommand(ctx, "ip", "-4", "rule", "show"); err == nil &&
		strings.Contains(ruleOut, "fwmark 0x1001") && strings.Contains(ruleOut, fmt.Sprintf("lookup %d", spec.Table)) {
		errs = append(errs, "policy rule still present")
	}
	if routeOut, err := runCommand(ctx, "ip", "-4", "route", "show", "table", fmt.Sprintf("%d", spec.Table)); err == nil && strings.TrimSpace(routeOut) != "" {
		errs = append(errs, "policy route table is not empty")
	}
	if _, err := runCommand(ctx, "nft", "list", "table", "inet", "tunflow"); err == nil {
		errs = append(errs, "nft table still present")
	}
	if fw4Out, err := runCommand(ctx, "nft", "list", "chain", "inet", "fw4", "forward"); err == nil &&
		strings.Contains(fw4Out, `comment "tunflow"`) {
		errs = append(errs, "fw4 allow rule still present")
	}
	if len(errs) > 0 {
		return fmt.Errorf("cleanup policy: %s", strings.Join(errs, "; "))
	}
	return nil
}

func (b linuxBackend) fw4RuleHandles(ctx context.Context) []string {
	out, err := runCommand(ctx, "nft", "-a", "list", "chain", "inet", "fw4", "forward")
	if err != nil {
		return nil
	}
	var handles []string
	for _, match := range fw4RuleHandlePattern.FindAllStringSubmatch(out, -1) {
		if len(match) == 2 {
			handles = append(handles, match[1])
		}
	}
	return handles
}

func (b linuxBackend) RemoveDevice(ctx context.Context, device string) error {
	if device == "" {
		return nil
	}
	if _, err := runCommand(ctx, "ip", "link", "show", "dev", device); err != nil {
		return nil
	}
	if _, err := runCommand(ctx, "ip", "link", "delete", "dev", device); err != nil {
		return fmt.Errorf("remove TUN device %s: %w", device, err)
	}
	return nil
}
