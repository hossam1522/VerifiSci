// Package cache is a small on-disk JSON cache under os.UserCacheDir()/verifisci
// (honours XDG_CACHE_HOME). Callers must only Set successful lookups.
package cache

import (
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// dir is resolved per call so tests/smokes can isolate it via XDG_CACHE_HOME.
func dir() string {
	base, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(base, "verifisci")
}

// Key hashes prefix and args with a NUL separator so ("a|b","c") and ("a","b|c") differ.
func Key(prefix string, args ...string) string {
	hash := md5.Sum([]byte(prefix + "\x00" + strings.Join(args, "\x00")))
	return hex.EncodeToString(hash[:])
}

func Get[T any](key string, maxAge time.Duration) (*T, bool) {
	d := dir()
	if d == "" {
		return nil, false
	}
	path := filepath.Join(d, key)
	info, err := os.Stat(path)
	if err != nil {
		return nil, false
	}
	if time.Since(info.ModTime()) > maxAge {
		_ = os.Remove(path)
		return nil, false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	var res T
	if err := json.Unmarshal(data, &res); err != nil {
		_ = os.Remove(path)
		return nil, false
	}
	return &res, true
}

// Set writes atomically (temp file in the same dir + rename), file 0600, dir 0700.
func Set(key string, data any) error {
	d := dir()
	if d == "" {
		return nil
	}
	bytes, err := json.Marshal(data)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(d, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(d, ".tmp-"+key+"-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // no-op after a successful rename
	if _, err := tmp.Write(bytes); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(d, key))
}
