package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestAccess(t *testing.T) {
	dir := t.TempDir()
	init, err := InitAccess(dir)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "access.json")
	b, _ := os.ReadFile(path)
	var roles map[string]string
	if json.Unmarshal(b, &roles) != nil {
		t.Fatal("provisioning failed")
	}
	handler := init(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("authorization forwarded")
		}
		w.WriteHeader(204)
	}))
	for _, test := range []struct {
		role, method string
		status       int
	}{{"", "GET", 401}, {"viewer", "GET", 204}, {"viewer", "POST", 403}, {"admin", "PUT", 204}} {
		r := httptest.NewRequest(test.method, "/api/v1/health", nil)
		if test.role != "" {
			r.SetBasicAuth(test.role, roles[test.role])
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != test.status {
			t.Fatalf("%s %s %d", test.role, test.method, w.Code)
		}
	}
	if err = os.WriteFile(path, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = InitAccess(dir); err == nil {
		t.Fatal("invalid access file did not fail closed")
	}
}
