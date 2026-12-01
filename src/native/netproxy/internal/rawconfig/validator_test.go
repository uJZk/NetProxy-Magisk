package rawconfig

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSingBoxValidatorBoundsCheckAndPreservesErrors(t *testing.T) {
	dir := t.TempDir()
	core := filepath.Join(dir, "core")
	writeCore := func(script string) {
		t.Helper()
		if err := os.WriteFile(core, []byte("#!/bin/sh\n"+script+"\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	writeCore("echo 'unsupported field' >&2; exit 1")
	validate := singBoxValidator(core, dir, time.Second)
	if err := validate(t.Context(), "config.json"); err == nil || !strings.Contains(err.Error(), "unsupported field") {
		t.Fatalf("检查诊断丢失: %v", err)
	}

	writeCore("exec sleep 10")
	validate = singBoxValidator(core, dir, 100*time.Millisecond)
	started := time.Now()
	if err := validate(context.Background(), "config.json"); !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "检查超时") {
		t.Fatalf("检查超时未返回: %v", err)
	}
	if time.Since(started) > 3*time.Second {
		t.Fatal("检查超时后未及时返回")
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := validate(ctx, "config.json"); !errors.Is(err, context.Canceled) {
		t.Fatalf("调用方取消未保留: %v", err)
	}
}

func TestSingBoxValidatorBoundsInheritedOutputPipe(t *testing.T) {
	dir := t.TempDir()
	core := filepath.Join(dir, "core")
	if err := os.WriteFile(core, []byte("#!/bin/sh\nsleep 5 &\nwait\n"), 0700); err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	err := singBoxValidator(core, dir, 100*time.Millisecond)(context.Background(), "config.json")
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(started) > 3*time.Second {
		t.Fatalf("继承输出管道使检查停滞: %v，耗时 %s", err, time.Since(started))
	}
}
