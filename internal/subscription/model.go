package subscription

import (
	"context"
	"errors"
	"fmt"
	"net"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	KindURL  = "url"
	KindYAML = "yaml"

	StatusNever = "never"
	StatusOK    = "ok"
	StatusError = "error"

	SourceSubscription = "subscription"
	SourceManual       = "manual"

	// MaxSubscriptionBytes bounds both uploaded local YAML and responses from
	// subscription endpoints.
	MaxSubscriptionBytes = 5 << 20
	maxNodeConfigBytes   = 64 << 10
	maxSubscriptionNodes = 5000
)

var (
	ErrInvalid              = errors.New("subscription: invalid request")
	ErrFetchFailed          = errors.New("subscription: fetch failed")
	ErrParseFailed          = errors.New("subscription: parse failed")
	ErrSubscriptionNotFound = errors.New("subscription: not found")
	ErrSubscriptionInUse    = errors.New("subscription: in use by an interface")
	ErrNodeNotFound         = errors.New("node: not found")
	ErrNodeInUse            = errors.New("node: in use by an interface")
	ErrNodeManaged          = errors.New("node: managed by a subscription")
	ErrCoreNotPrepared      = errors.New("node: core runtime is not prepared")
	ErrDelayFailed          = errors.New("node: delay test failed")
	ErrDelayTimeout         = errors.New("node: delay test timed out")
	ErrDelayUnavailable     = errors.New("node: proxy is unavailable")
)

var (
	nodeTypePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)
)

// Subscription is the safe, persisted view of one subscription source. RawURL
// and Content are deliberately unexported so no JSON encoder or API handler
// can accidentally expose secrets.
type Subscription struct {
	ID            string
	Name          string
	Kind          string
	SourceHost    string
	Status        string
	LastError     string
	LastAttemptAt string
	LastSuccessAt string
	NodeCount     int
	SkippedCount  int
	CreatedAt     time.Time
	UpdatedAt     time.Time

	rawURL  string
	content string
}

// NodeSource records where a deduplicated node came from.
type NodeSource struct {
	Kind             string
	SubscriptionID   string
	SubscriptionName string
	OriginName       string
}

// Node is a normalized, deduplicated proxy node. Config is kept in memory for
// the runtime and delay tester only; it contains credentials and must never be
// returned by the API.
type Node struct {
	ID          string
	Name        string
	Type        string
	Server      string
	Port        int
	Sources     []NodeSource
	Manual      bool
	Detached    bool
	CreatedAt   time.Time
	UpdatedAt   time.Time
	Config      map[string]any `json:"-"`
	Fingerprint string         `json:"-"`
}

// CreateSubscriptionRequest creates a URL or local-YAML subscription and
// attempts its initial import. Empty Kind is inferred from URL or Content.
type CreateSubscriptionRequest struct {
	Name    string
	Kind    string
	URL     string
	Content string
}

// UpdateSubscriptionRequest changes the display name and optionally replaces
// the source. Kind and the original source cannot be returned through the API;
// omitting URL or Content keeps the stored secret.
type UpdateSubscriptionRequest struct {
	Name    *string
	URL     *string
	Content *string
}

// CreateNodeRequest defines a manual node. Config contains protocol-specific
// Mihomo fields (credentials included) and is never echoed by the API.
type CreateNodeRequest struct {
	Name   string
	Type   string
	Server string
	Port   int
	Config map[string]any
}

// DelayResult is the result of a real Mihomo proxy delay check.
type DelayResult struct {
	NodeID   string
	DelayMs  int
	TestedAt time.Time
}

// DelayTester is implemented by the runtime owner (iface.Manager). It owns the
// core extraction and process lifecycle; the subscription package only stores
// node configuration and delegates the probe.
type DelayTester interface {
	TestNodeDelay(ctx context.Context, node Node) (int, error)
}

type safeError struct {
	kind    error
	message string
}

func (e *safeError) Error() string { return e.message }
func (e *safeError) Unwrap() error { return e.kind }

func invalid(format string, args ...any) error {
	return &safeError{kind: ErrInvalid, message: fmt.Sprintf(format, args...)}
}

func fetchError(format string, args ...any) error {
	return &safeError{kind: ErrFetchFailed, message: fmt.Sprintf(format, args...)}
}

func parseError(format string, args ...any) error {
	return &safeError{kind: ErrParseFailed, message: fmt.Sprintf(format, args...)}
}

func validateSubscriptionName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return "", invalid("subscription name is required")
	}
	if utf8.RuneCountInString(name) > 100 {
		return "", invalid("subscription name is too long")
	}
	if strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return "", invalid("subscription name contains unsupported control characters")
	}
	return name, nil
}

func validateNodeName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return "", invalid("node name is required")
	}
	if utf8.RuneCountInString(name) > 128 {
		return "", invalid("node name is too long")
	}
	if strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return "", invalid("node name contains unsupported control characters")
	}
	return name, nil
}

func validateNodeType(raw string) (string, error) {
	nodeType := strings.ToLower(strings.TrimSpace(raw))
	if !nodeTypePattern.MatchString(nodeType) {
		return "", invalid("node type is invalid")
	}
	return nodeType, nil
}

func validateNodeServer(raw string) (string, error) {
	server := strings.TrimSpace(raw)
	if server == "" || len(server) > 253 {
		return "", invalid("node server is invalid")
	}
	if strings.IndexFunc(server, func(r rune) bool {
		return unicode.IsControl(r) || unicode.IsSpace(r)
	}) >= 0 || strings.ContainsAny(server, `/\?#`) {
		return "", invalid("node server is invalid")
	}
	if strings.Contains(server, ":") && net.ParseIP(server) == nil {
		return "", invalid("node server must not include a port")
	}
	return server, nil
}

func validatePort(port int) error {
	if port < 1 || port > 65535 {
		return invalid("node port must be between 1 and 65535")
	}
	return nil
}
