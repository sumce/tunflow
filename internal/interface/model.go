package iface

import (
	"context"
	"errors"
	"net"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/sumce/tunflow/internal/core"
	"github.com/sumce/tunflow/internal/subscription"
)

// Interface states are deliberately small: the API only reports running after
// the TUN device and the policy route were verified.
const (
	StateStopped = "stopped"
	StateRunning = "running"
	StateError   = "error"

	ExitModeSocks5 = "socks5"
	ExitModeNode   = "node"
	ExitModePolicy = "policy"
)

const (
	// Single-interface MVP constants. They are reserved for TunFlow's own
	// nftables table, fwmark, ip rule priority and routing table.
	mvpTable       = 2001
	mvpMark        = 0x1001
	mvpRulePref    = 9000
	tunSubnet      = "198.18.0.0/30"
	tunLocalIP     = "198.18.0.1"
	tunPeerIP      = "198.18.0.2"
	tunAliasPrefix = "tunflow:"
	routeProto     = 200
)

var (
	ErrNotFound        = errors.New("interface: not found")
	ErrExists          = errors.New("interface: already exists")
	ErrInvalid         = errors.New("interface: invalid request")
	ErrCoreNotReady    = errors.New("interface: core runtime is not prepared")
	ErrBackend         = errors.New("interface: runtime backend failed")
	ErrBusy            = errors.New("interface: runtime operation already in progress")
	ErrExitUnavailable = errors.New("interface: candidate exit preflight failed")
	// ErrApplyFailed reports that a running interface rejected the candidate
	// configuration but the previous configuration was restored and is
	// running again. ErrRollbackFailed reports the worse case where the
	// previous configuration could not be restored. Both are mapped to
	// explicit API errors so a failed switch is never presented as a generic
	// internal error.
	ErrApplyFailed    = errors.New("interface: apply failed; previous configuration restored")
	ErrRollbackFailed = errors.New("interface: previous configuration could not be restored")
)

var (
	interfaceNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,31}$`)
	nodeIDPattern        = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	versionPattern       = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+(?:[-+][0-9A-Za-z.-]+)?$`)
	hostnameLabelPattern = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?$`)
)

// Interface is the persisted desired configuration plus the last observed
// runtime state. Socks5Username/Socks5Password are intentionally excluded from
// JSON; API responses use HasCredentials instead.
type Interface struct {
	ConfiguredIPv4 string    `json:"configuredIPv4,omitempty"`
	TunIPv4        string    `json:"tunIPv4,omitempty"`
	TunIPv6        string    `json:"tunIPv6,omitempty"`
	TunMTU         int       `json:"tunMTU,omitempty"`
	NetifdProtocol string    `json:"netifdProtocol,omitempty"`
	LogicalName    string    `json:"logicalName,omitempty"`
	Revision       int64     `json:"revision,omitempty"`
	RuleCount      int       `json:"ruleCount,omitempty"`
	ID             string    `json:"id"`
	Name           string    `json:"name"`
	SourceIP       string    `json:"sourceIp"`
	ExitMode       string    `json:"exitMode"`
	NodeID         string    `json:"nodeId"`
	NodeName       string    `json:"nodeName"`
	Socks5Host     string    `json:"socks5Host"`
	Socks5Port     int       `json:"socks5Port"`
	Socks5Username string    `json:"-"`
	Socks5Password string    `json:"-"`
	HasCredentials bool      `json:"hasCredentials"`
	State          string    `json:"state"`
	LastError      string    `json:"lastError"`
	CoreVersion    string    `json:"coreVersion"`
	Device         string    `json:"device"`
	CreatedAt      time.Time `json:"createdAt"`
	UpdatedAt      time.Time `json:"updatedAt"`
}

// CreateRequest is the validated input for POST /api/v1/interfaces.
type CreateRequest struct {
	TunIPv4        string
	Name           string
	SourceIP       string
	ExitMode       string
	NodeID         string
	Socks5Host     string
	Socks5Port     int
	Socks5Username string
	Socks5Password string
}

// UpdateRequest updates the editable fields. Empty credential strings keep the
// existing credentials; changing credentials requires both values.
type UpdateRequest struct {
	Name           string
	SourceIP       string
	ExitMode       string
	NodeID         string
	Socks5Host     string
	Socks5Port     int
	Socks5Username string
	Socks5Password string
}

// RuntimeStatus reports the prepared Mihomo executable for the current host
// architecture. It never exposes filesystem paths.
type RuntimeStatus struct {
	Ready             bool   `json:"ready"`
	Version           string `json:"version"`
	Arch              string `json:"arch"`
	Running           bool   `json:"running"`
	RunningInterfaces int    `json:"runningInterfaces"`
	RunningVersion    string `json:"runningVersion"`
}

// Diagnostic states are intentionally distinct from the interface lifecycle
// state. "running" only means the engine and policy were applied; it does not
// prove that the selected exit can carry traffic.
const (
	DiagnosticOK      = "ok"
	DiagnosticFailed  = "failed"
	DiagnosticSkipped = "skipped"

	DiagnosticOverallStopped  = "stopped"
	DiagnosticOverallHealthy  = "healthy"
	DiagnosticOverallDegraded = "degraded"
	DiagnosticOverallFailed   = "failed"
)

// DiagnosticCheck is one live observation for an interface. Status is "ok",
// "failed" or "skipped"; Message only carries safe, user-facing text.
type DiagnosticCheck struct {
	ID        string `json:"id"`
	Status    string `json:"status"`
	Message   string `json:"message"`
	LatencyMs *int   `json:"latencyMs,omitempty"`
}

// Diagnostics separates the runtime pieces (engine, TUN, policy routing,
// nftables, firewall4) from exit connectivity and an actual HTTP request
// through the exit. Overall is healthy only when every required check is ok.
type Diagnostics struct {
	InterfaceID string            `json:"interfaceId"`
	State       string            `json:"state"`
	Overall     string            `json:"overall"`
	CheckedAt   time.Time         `json:"checkedAt"`
	Checks      []DiagnosticCheck `json:"checks"`
}

// ArtifactSource is implemented by storage.CoreStore. Only verified official
// archives (trusted SHA-256, matching size and local architecture) reach the
// runtime extraction path.
type ArtifactSource interface {
	ListArtifacts(ctx context.Context) ([]core.Artifact, error)
	VerifiedArtifactPath(ctx context.Context, version, arch string) (string, core.Artifact, error)
}

// NodeProvider is implemented by subscription.Manager. It supplies the full
// private proxy configuration for an interface's selected node.
type NodeProvider interface {
	GetNode(ctx context.Context, id string) (subscription.Node, bool, error)
}

// DelayBackend owns the temporary Mihomo process used for a per-node proxy
// delay check. The manager generates the config and the backend only starts,
// queries and stops the process.
type DelayBackend interface {
	ProbeNode(ctx context.Context, spec DelaySpec) (int, error)
}

type DelaySpec struct {
	BinaryPath  string
	RuntimeDir  string
	ConfigPath  string
	LogPath     string
	ControlPort int
	Secret      string
	ProxyName   string
	ProxyGroup  string
	// Preflight permits a second independent target during an exit change.
	Preflight bool
	// The isolated engine checks automatic group members asynchronously.
	HealthMembers []string
	// An explicit exit-address request runs inside the same isolated engine.
	Exit     *Exit
	ExitPort int
	// MixedProxyPort configures a temporary authenticated HTTP/SOCKS proxy on
	// loopback for an isolated speed measurement. It is never used by a running
	// interface.
	MixedProxyPort int
}

// Backend owns the platform-specific Mihomo process, TUN device and policy
// routing. Tests substitute a fake implementation; non-Linux builds return a
// clear unsupported error instead of pretending the data path works.
type Backend interface {
	FreeBytes(path string) (uint64, error)
	VerifyCore(ctx context.Context, binaryPath, version string) error
	CheckConflicts(ctx context.Context, spec EngineSpec) error
	// A transition guard outlives policy cleanup and a failed rollback.
	ProtectTraffic(ctx context.Context, spec EngineSpec) error
	ReleaseTraffic(ctx context.Context, interfaceID string) error
	StartEngine(ctx context.Context, spec EngineSpec) (EngineHandle, error)
	InstallPolicy(ctx context.Context, spec EngineSpec) error
	RepairPolicy(ctx context.Context, spec EngineSpec) error
	VerifyPolicy(ctx context.Context, spec EngineSpec) error
	DiagnosePolicy(ctx context.Context, spec EngineSpec) []DiagnosticCheck
	StopEngine(ctx context.Context, handle EngineHandle) error
	RemovePolicy(ctx context.Context, spec EngineSpec) error
	RemoveDevice(ctx context.Context, spec EngineSpec) error
}

type EngineHandle interface {
	Done() <-chan struct{}
	Wait() error
}

// EngineSpec is the complete, self-contained desired runtime state for one
// interface. It is never returned by the API.
type EngineSpec struct {
	InterfaceID  string
	Name         string
	Device       string
	SourceIP     string
	ExitMode     string
	NodeID       string
	NodeConfig   map[string]any
	Socks5Host   string
	Socks5Port   int
	Username     string
	Password     string
	CoreVersion  string
	BinaryPath   string
	RuntimeDir   string
	ConfigPath   string
	LogPath      string
	Table        int
	Mark         uint32
	RulePref     int
	ExcludeCIDRs []string
	Mask         uint32
}

func currentArch() string {
	switch runtime.GOARCH {
	case core.ArchAMD64:
		return core.ArchAMD64
	case core.ArchARM64:
		return core.ArchARM64
	default:
		return runtime.GOARCH
	}
}

func normalizeCreate(req CreateRequest) (CreateRequest, error) {
	req.Name = strings.TrimSpace(req.Name)
	req.SourceIP = strings.TrimSpace(req.SourceIP)
	req.ExitMode = strings.ToLower(strings.TrimSpace(req.ExitMode))
	if req.ExitMode == "" {
		req.ExitMode = ExitModeSocks5
	}
	req.Socks5Host = strings.TrimSpace(req.Socks5Host)
	req.NodeID = strings.TrimSpace(req.NodeID)
	if err := validateName(req.Name); err != nil {
		return req, err
	}
	if err := validateSourceIP(req.SourceIP); err != nil {
		return req, err
	}
	switch req.ExitMode {
	case ExitModeSocks5:
		req.NodeID = ""
	case ExitModeNode:
		if !nodeIDPattern.MatchString(req.NodeID) {
			return req, invalid("nodeId is required and must reference a known node")
		}
		req.Socks5Host = ""
		req.Socks5Port = 0
		req.Socks5Username = ""
		req.Socks5Password = ""
		return req, nil
	default:
		return req, invalid("exitMode must be socks5 or node")
	}
	host, err := normalizeSocks5Host(req.Socks5Host)
	if err != nil {
		return req, err
	}
	req.Socks5Host = host
	if req.Socks5Port < 1 || req.Socks5Port > 65535 {
		return req, invalid("socks5Port must be between 1 and 65535")
	}
	if err := validateCredentials(req.Socks5Username, req.Socks5Password); err != nil {
		return req, err
	}
	return req, nil
}

func normalizeUpdate(req UpdateRequest, existing Interface) (UpdateRequest, error) {
	exitMode := strings.TrimSpace(req.ExitMode)
	if exitMode == "" {
		// An update without exitMode keeps the currently selected mode. This
		// keeps older API clients (always socks5) working while allowing a
		// node-mode interface to be renamed without silently switching modes.
		exitMode = existing.ExitMode
	}
	nodeID := strings.TrimSpace(req.NodeID)
	if nodeID == "" && exitMode == ExitModeNode && strings.TrimSpace(req.ExitMode) == "" {
		nodeID = existing.NodeID
	}
	normalized, err := normalizeCreate(CreateRequest{
		Name: req.Name, SourceIP: req.SourceIP, ExitMode: exitMode, NodeID: nodeID,
		Socks5Host: req.Socks5Host, Socks5Port: req.Socks5Port,
		Socks5Username: req.Socks5Username, Socks5Password: req.Socks5Password,
	})
	if err != nil {
		return req, err
	}
	// Clearing both credential fields keeps the stored credential pair.
	if normalized.ExitMode == ExitModeSocks5 &&
		normalized.Socks5Username == "" && normalized.Socks5Password == "" {
		normalized.Socks5Username = existing.Socks5Username
		normalized.Socks5Password = existing.Socks5Password
	}
	if err := validateCredentials(normalized.Socks5Username, normalized.Socks5Password); err != nil {
		return req, err
	}
	return UpdateRequest{
		Name: normalized.Name, SourceIP: normalized.SourceIP,
		ExitMode: normalized.ExitMode, NodeID: normalized.NodeID,
		Socks5Host: normalized.Socks5Host, Socks5Port: normalized.Socks5Port,
		Socks5Username: normalized.Socks5Username, Socks5Password: normalized.Socks5Password,
	}, nil
}

func validateName(name string) error {
	if !interfaceNamePattern.MatchString(name) {
		return invalid("name must be 2-32 lowercase letters, digits or hyphens")
	}
	return nil
}

func validateSourceIP(raw string) error {
	ip := net.ParseIP(raw)
	if ip == nil || ip.To4() == nil {
		return invalid("sourceIp must be an IPv4 address")
	}
	ip = ip.To4()
	if ip.IsUnspecified() || ip.IsLoopback() || ip.IsMulticast() || ip.Equal(net.IPv4bcast) {
		return invalid("sourceIp must be a unicast LAN client address")
	}
	if ip[0] == 198 && (ip[1]&0xfe) == 18 {
		return invalid("sourceIp must not use the TunFlow TUN benchmark range 198.18.0.0/15")
	}
	return nil
}

func normalizeSocks5Host(raw string) (string, error) {
	host := strings.TrimSpace(raw)
	if host == "" || len(host) > 253 || strings.ContainsAny(host, " \t\r\n/@\\?#") {
		return "", invalid("socks5Host is invalid")
	}
	if ip := net.ParseIP(host); ip != nil {
		if ip.To4() == nil {
			return "", invalid("socks5Host must be an IPv4 address or hostname")
		}
		return ip.String(), nil
	}
	if strings.HasSuffix(host, ".") {
		host = strings.TrimSuffix(host, ".")
	}
	labels := strings.Split(host, ".")
	if len(labels) == 0 {
		return "", invalid("socks5Host is invalid")
	}
	for _, label := range labels {
		if !hostnameLabelPattern.MatchString(label) {
			return "", invalid("socks5Host is invalid")
		}
	}
	return strings.ToLower(host), nil
}

func validateCredentials(username, password string) error {
	if len(username) > 255 || len(password) > 255 {
		return invalid("SOCKS5 credentials are too long")
	}
	for _, value := range []string{username, password} {
		if strings.ContainsAny(value, "\r\n\x00") {
			return invalid("SOCKS5 credentials contain unsupported control characters")
		}
	}
	if (username == "") != (password == "") {
		return invalid("username and password must be provided together")
	}
	return nil
}

func validateVersion(version string) error {
	if version == "" || !versionPattern.MatchString(version) {
		return invalid("core version is invalid")
	}
	return nil
}

func invalid(message string) error {
	return &invalidError{message: message}
}

type invalidError struct{ message string }

func (e *invalidError) Error() string { return e.message }
func (e *invalidError) Unwrap() error { return ErrInvalid }
