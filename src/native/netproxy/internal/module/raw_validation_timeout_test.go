package module

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestImportTimeoutRestoresConfigAndReleasesLifecycleLock(t *testing.T) {
	o := StandaloneOptions(t.TempDir())
	o.StateFile = filepath.Join(o.ModuleDir, "state", "service.json")
	if err := os.MkdirAll(o.SingBoxDir, 0700); err != nil {
		t.Fatal(err)
	}
	o.SingBoxPath = filepath.Join(o.ModuleDir, "validator")
	if err := os.WriteFile(o.SingBoxPath, []byte("#!/bin/sh\nexec sleep 10\n"), 0700); err != nil {
		t.Fatal(err)
	}
	_, installed, _ := rawPaths(o)
	if err := os.WriteFile(installed, []byte(`{"old":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	candidate := filepath.Join(o.ModuleDir, "candidate.json")
	if err := os.WriteFile(candidate, []byte(`{"new":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if err := ImportRawFile(ctx, o, candidate); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("导入检查未按调用方期限终止: %v", err)
	}
	got, err := os.ReadFile(installed)
	if err != nil || string(got) != `{"old":true}` {
		t.Fatalf("检查失败后配置未恢复: %s, %v", got, err)
	}
	next, nextCancel := context.WithTimeout(t.Context(), time.Second)
	defer nextCancel()
	if err := ClearRawCache(next, o); err != nil {
		t.Fatalf("检查失败后生命周期锁未释放: %v", err)
	}
}
