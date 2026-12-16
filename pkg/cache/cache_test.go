package cache

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestCacheRoundTripPermsAndExpiry(t *testing.T) {
	base := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", base)
	t.Setenv("HOME", base)             // macOS UserCacheDir ignores XDG
	t.Setenv("LocalAppData", base)     // Windows
	posix := runtime.GOOS != "windows" // Windows reports no POSIX permission bits

	if Key("p", "a|b", "c") == Key("p", "a", "b|c") || Key("ab") == Key("a", "b") {
		t.Fatal("cache keys collide")
	}

	k := Key("test", "x")
	if err := Set(k, map[string]int{"n": 1}); err != nil {
		t.Fatal(err)
	}
	d := dir()
	if fi, err := os.Stat(d); err != nil || (posix && fi.Mode().Perm() != 0o700) {
		t.Fatalf("dir perms: %v %v", fi.Mode(), err)
	}
	path := filepath.Join(d, k)
	if fi, err := os.Stat(path); err != nil || (posix && fi.Mode().Perm() != 0o600) {
		t.Fatalf("file perms: %v %v", fi.Mode(), err)
	}
	entries, _ := os.ReadDir(d)
	if len(entries) != 1 {
		t.Fatalf("temp files left behind: %v", entries)
	}

	got, ok := Get[map[string]int](k, time.Hour)
	if !ok || (*got)["n"] != 1 {
		t.Fatalf("Get = %v %v", got, ok)
	}

	old := time.Now().Add(-2 * time.Hour)
	_ = os.Chtimes(path, old, old)
	if _, ok := Get[map[string]int](k, time.Hour); ok {
		t.Fatal("expired entry returned")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("expired entry not deleted")
	}
}
