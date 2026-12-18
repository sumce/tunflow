package server

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
)

// InitAccess provisions two independent machine-generated passwords. Only the
// local administrator can read them, never the WebUI or the request logger.
func InitAccess(dir string) (func(http.Handler) http.Handler, error) {
	path := filepath.Join(dir, "access.json")
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		var b [64]byte
		if _, err = rand.Read(b[:]); err != nil {
			return nil, err
		}
		raw, _ := json.MarshalIndent(map[string]string{"admin": hex.EncodeToString(b[:32]), "viewer": hex.EncodeToString(b[32:])}, "", "  ")
		f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
		if err != nil {
			return nil, err
		}
		_, writeErr := f.Write(raw)
		if err = errors.Join(writeErr, f.Sync(), f.Close()); err != nil {
			return nil, err
		}
		info, err = os.Lstat(path)
	}
	// Windows does not expose POSIX group/other permission bits through
	// os.FileMode; the ACL inherited from the data directory is the boundary
	// there. OpenWrt and other Unix builds keep the strict 0600 check.
	permissionsUnsafe := false
	if err == nil && runtime.GOOS != "windows" {
		permissionsUnsafe = info.Mode().Perm()&0077 != 0
	}
	if err != nil || !info.Mode().IsRegular() || permissionsUnsafe || info.Size() > 1024 {
		return nil, errors.New("invalid access.json or file permissions")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var roles map[string]string
	if json.Unmarshal(data, &roles) != nil || len(roles) != 2 || len(roles["admin"]) < 24 || len(roles["viewer"]) < 24 || roles["admin"] == roles["viewer"] {
		return nil, errors.New("invalid local access configuration")
	}
	admin := sha256.Sum256([]byte(roles["admin"]))
	viewer := sha256.Sum256([]byte(roles["viewer"]))
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			user, password, ok := r.BasicAuth()
			digest := sha256.Sum256([]byte(password))
			write := user == "admin" && subtle.ConstantTimeCompare(admin[:], digest[:]) == 1
			read := user == "viewer" && subtle.ConstantTimeCompare(viewer[:], digest[:]) == 1
			w.Header().Set("Cache-Control", "private, no-store")
			w.Header().Set("X-Frame-Options", "DENY")
			if !ok || (!write && !read) {
				w.Header().Set("WWW-Authenticate", `Basic realm="TunFlow", charset="UTF-8"`)
				http.Error(w, "Authentication required", http.StatusUnauthorized)
				return
			}
			if !write && r.Method != http.MethodGet && r.Method != http.MethodHead {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"error":"forbidden","message":"Admin access required"}`))
				return
			}
			r.Header.Del("Authorization")
			next.ServeHTTP(w, r)
		})
	}, nil
}
