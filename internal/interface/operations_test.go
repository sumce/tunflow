package iface

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/sumce/tunflow/internal/routing"
)

func TestCorePinRecovery(t *testing.T) {
	m, _ := newTestManager(t)
	ctx := context.Background()
	for _, v := range []string{"v1.19.35", "v1.19.34"} {
		if err := m.ActivateCore(ctx, v, false); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.ActivateCore(ctx, "", true); err != nil {
		t.Fatal(err)
	}
	if _, err := m.db.Exec("CREATE TRIGGER fail_write BEFORE INSERT ON settings WHEN new.key='core.previous' BEGIN SELECT RAISE(ABORT, 'failed'); END"); err != nil {
		t.Fatal(err)
	}
	err := m.ActivateCore(ctx, "v1.19.34", false)
	if !errors.Is(err, ErrApplyFailed) {
		t.Fatalf("expected restored, got %v", err)
	}
	c, err := m.CoreSelection(ctx)
	if err != nil || c.Selected != "v1.19.35" || c.Previous != "v1.19.34" {
		t.Fatal("wrong active/previous version")
	}
	if err = m.ActivateCore(ctx, "bad/path", false); err == nil {
		t.Fatal("invalid version")
	}
}
func TestBoundedHistory(t *testing.T) {
	var s series
	for i := int64(0); i < 400; i++ {
		s.push("1", Sample{At: i, Up: uint64(i)})
	}
	if h := s.history(); len(h) != sampleCount || h[0].At != 100 || h[len(h)-1].At != 399 {
		t.Fatal("history not bounded or chronological")
	}
	s.push("1", Sample{At: 401, Up: 1})
	if s.count != 1 {
		t.Fatal("counter reset not detected")
	}
	s.push("2", Sample{At: 402, Up: 10})
	if s.count != 1 {
		t.Fatal("link recreation not detected")
	}
}
func TestConnectionsAreScoped(t *testing.T) {
	data := `{"connections":[{"metadata":{"inboundName":"tf-in-a","network":"tcp","host":"private.example.invalid"},"rule":"RuleSet","rulePayload":"tf-geo-a-set:office"},{"metadata":{"inboundName":"tf-in-b"},"rule":"Match"}]}`
	result := summarize(strings.NewReader(data), listeners{"a": {Policy: routing.Policy{Rules: []routing.Rule{{ID: "media", Direction: "ip-set", Value: "set:office"}}}}})
	b, _ := json.Marshal(result)
	if len(result) != 1 || result["a"].Rules["media"] != 1 || result["a"].TCP != 1 || strings.Contains(string(b), "private") {
		t.Fatal("incorrect attribution or unexpected metadata")
	}
	if summarize(strings.NewReader("{}"), listeners{}) != nil {
		t.Fatal("absent connections should be unknown")
	}
	// Mihomo serializes an empty connection list as an explicit JSON null.
	// That is a known zero, not a failed snapshot.
	empty := summarize(strings.NewReader(`{"connections":null}`), listeners{"a": {Policy: routing.Policy{}}})
	if len(empty) != 1 || empty["a"] == nil || empty["a"].Open != 0 {
		t.Fatalf("explicit null connections = %#v, want known zero", empty)
	}
}
func TestExitResponse(t *testing.T) {
	for _, bad := range []string{`{"success":true,"ip":"127.0.0.1","country":"test"}`, `{"success":false}`, strings.Repeat(" ", 16385)} {
		if _, err := parseExit(strings.NewReader(bad)); err == nil {
			t.Fatal("invalid probe accepted")
		}
	}
	result, err := parseExit(strings.NewReader(`{"success":true,"ip":"203.0.113.80","country":"Example","region":"Lab"}`))
	if err != nil || result.Region != "Lab" {
		t.Fatal("failed to read exit response")
	}
}
func BenchmarkSeries(b *testing.B) {
	var s series
	for i := 0; i < b.N; i++ {
		s.push("1", Sample{At: int64(i), Up: uint64(i)})
	}
}
