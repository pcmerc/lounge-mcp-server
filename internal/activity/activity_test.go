package activity

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestRotateAndRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.jsonl")
	l, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	l.MaxBytes, l.Keep = 2000, 2
	for i := 0; i < 100; i++ {
		if err := l.Add(Entry{Who: fmt.Sprintf("u%d", i%3), Action: "sign-in", OK: i%10 != 0}); err != nil {
			t.Fatalf("l.Add: %v", err)
		}
	}
	if _, err := os.Stat(path + ".1"); err != nil {
		t.Fatal("not rotated")
	}
	if _, err := os.Stat(path + ".3"); err == nil {
		t.Fatal("kept too many")
	}
	all, _ := l.Read(Filter{Limit: 1000})
	if len(all) == 0 || len(all) >= 100 || !all[0].At.After(all[len(all)-1].At) && !all[0].At.Equal(all[len(all)-1].At) {
		t.Fatalf("read %d", len(all))
	}
	failed, _ := l.Read(Filter{Failed: true, Who: "u0"})
	for _, e := range failed {
		if e.OK || e.Who != "u0" {
			t.Fatalf("filter: %+v", e)
		}
	}
	if st, _ := os.Stat(path); runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 { // Windows: no Unix modes
		t.Errorf("mode %v", st.Mode())
	}
}
