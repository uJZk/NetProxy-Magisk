//go:build linux

package module

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Fanju6/NetProxy-Magisk/src/native/netproxy/internal/hotspot"
	"github.com/Fanju6/NetProxy-Magisk/src/native/netproxy/internal/paths"
	"github.com/Fanju6/NetProxy-Magisk/src/native/netproxy/internal/service"
)

func TestRawTransactionsRestoreServiceAfterStopStateWriteFailure(t *testing.T) {
	cc, err := exec.LookPath("cc")
	if err != nil {
		t.Skip("C compiler unavailable")
	}
	for _, operation := range []string{"switch", "import"} {
		t.Run(operation, func(t *testing.T) {
			root := t.TempDir()
			o := newTestOptions(root)
			o.SingBoxPath = filepath.Join(root, "sing-box")
			program := filepath.Join(root, "fake.c")
			code := `#include <string.h>
#include <unistd.h>
int main(int n, char **v) {
 if (n==4 && !strcmp(v[1],"check")) return 0;
 if (n!=5 || strcmp(v[1],"run")) return 2;
 for (;;) pause();
}`
			if err := os.WriteFile(program, []byte(code), 0600); err != nil {
				t.Fatal(err)
			}
			if out, err := exec.Command(cc, "-o", o.SingBoxPath, program).CombinedOutput(); err != nil {
				t.Fatalf("compile: %s: %v", out, err)
			}
			if err := os.MkdirAll(o.SingBoxDir, 0700); err != nil {
				t.Fatal(err)
			}
			_, source, _ := rawPaths(o)
			originalConfig := `{"outbounds":[]}`
			if err := os.WriteFile(source, []byte(originalConfig), 0600); err != nil {
				t.Fatal(err)
			}
			if err := writeRawSettings(o, RawSettings{Enabled: true}); err != nil {
				t.Fatal(err)
			}
			slot, _ := coreSlot(o, "testing")
			if err := os.MkdirAll(filepath.Dir(slot), 0700); err != nil {
				t.Fatal(err)
			}
			binary, err := os.ReadFile(o.SingBoxPath)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(slot, binary, 0700); err != nil {
				t.Fatal(err)
			}
			before, err := os.Stat(o.SingBoxPath)
			if err != nil {
				t.Fatal(err)
			}
			oldJoin := rawJoinRootCgroup
			rawJoinRootCgroup = func(int) error { return nil }
			defer func() { rawJoinRootCgroup = oldJoin }()
			if err := StartService(t.Context(), o); err != nil {
				t.Fatal(err)
			}
			defer StopService(context.Background(), o)
			first, err := ReadServiceState(o.StateFile)
			if err != nil {
				t.Fatal(err)
			}
			stateErr := errors.New("stopping state write failed")
			writeOriginal := writeServiceState
			writeServiceState = func(path, state string, pid, startedAt, readyAt int64, message string, identity ...ServiceIdentity) error {
				if state == "stopping" {
					return stateErr
				}
				return writeOriginal(path, state, pid, startedAt, readyAt, message, identity...)
			}
			defer func() { writeServiceState = writeOriginal }()
			if operation == "switch" {
				err = SwitchCore(t.Context(), o, "testing")
			} else {
				incoming := filepath.Join(root, "new.json")
				if err := os.WriteFile(incoming, []byte(`{"outbounds":[{"type":"direct"}]}`), 0600); err != nil {
					t.Fatal(err)
				}
				err = ImportRawFile(t.Context(), o, incoming)
			}
			writeServiceState = writeOriginal
			if !errors.Is(err, stateErr) {
				t.Fatalf("expected stop error, got %v", err)
			}
			current, err := os.Stat(o.SingBoxPath)
			if err != nil || !os.SameFile(before, current) {
				t.Fatalf("original core changed: %v", err)
			}
			content, err := os.ReadFile(source)
			if err != nil || string(content) != originalConfig {
				t.Fatalf("original config changed: %s: %v", content, err)
			}
			state, err := ReadServiceState(o.StateFile)
			if err != nil || state.State != "running" || state.PID == first.PID || service.FindProcess(o.SingBoxPath, int(state.PID)) != int(state.PID) {
				t.Fatalf("original service not restored: %+v: %v", state, err)
			}
		})
	}
}

func TestRawTransactionDoesNotRestartWhenSnapshotRestoreFails(t *testing.T) {
	cc, err := exec.LookPath("cc")
	if err != nil {
		t.Skip("C compiler unavailable")
	}
	root := t.TempDir()
	o := newTestOptions(root)
	o.SingBoxPath = filepath.Join(root, "sing-box")
	program := filepath.Join(root, "fake.c")
	code := `#include <stdio.h>
#include <string.h>
#include <sys/stat.h>
#include <unistd.h>
int main(int n, char **v) {
 if (n==4 && !strcmp(v[1],"check")) return 0;
 if (n!=5 || strcmp(v[1],"run")) return 2;
 FILE *f=fopen(v[4],"r"); if (!f) return 3;
 char buf[1024]; size_t size=fread(buf,1,sizeof(buf)-1,f); buf[size]=0; fclose(f);
 if (strstr(buf,"direct")) { unlink(v[4]); mkdir(v[4],0700); return 4; }
 for (;;) pause();
}`
	if err := os.WriteFile(program, []byte(code), 0600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(cc, "-o", o.SingBoxPath, program).CombinedOutput(); err != nil {
		t.Fatalf("compile: %s: %v", out, err)
	}
	if err := os.MkdirAll(o.SingBoxDir, 0700); err != nil {
		t.Fatal(err)
	}
	_, source, _ := rawPaths(o)
	if err := os.WriteFile(source, []byte(`{"outbounds":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := writeRawSettings(o, RawSettings{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	oldJoin := rawJoinRootCgroup
	rawJoinRootCgroup = func(int) error { return nil }
	defer func() { rawJoinRootCgroup = oldJoin }()
	if err := StartService(t.Context(), o); err != nil {
		t.Fatal(err)
	}
	defer StopService(context.Background(), o)
	incoming := filepath.Join(root, "new.json")
	if err := os.WriteFile(incoming, []byte(`{"outbounds":[{"type":"direct"}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	err = ImportRawFile(t.Context(), o, incoming)
	if err == nil || !strings.Contains(err.Error(), "恢复原配置失败，未重新启动服务") {
		t.Fatalf("missing restore error: %v", err)
	}
	if service.FindProcess(o.SingBoxPath, 0) != 0 {
		t.Fatal("service restarted with unconfirmed configuration")
	}
	if info, err := os.Stat(source); err != nil || !info.IsDir() {
		t.Fatalf("test did not prevent restoration: %v", err)
	}
}

func TestRawProcessUsesOnlyDownloadedConfigAndRestarts(t *testing.T) {
	cc, err := exec.LookPath("cc")
	if err != nil {
		t.Skip("C compiler unavailable")
	}
	root := t.TempDir()
	o := newTestOptions(root)
	o.SingBoxPath = filepath.Join(root, "sing-box")
	source := `#include <stdio.h>
#include <string.h>
#include <unistd.h>
int main(int n, char **v) {
 if (n==4 && !strcmp(v[1],"check") && !strcmp(v[2],"-c")) return access(v[3],R_OK)!=0;
 if (n!=5 || strcmp(v[1],"run") || strcmp(v[2],"--disable-color") || strcmp(v[3],"-c")) return 2;
 FILE *in=fopen(v[4],"r"), *out=fopen("seen.json","w"); if (!in || !out) return 3;
 char buf[4096]; size_t size=fread(buf,1,sizeof(buf)-1,in); buf[size]=0; fwrite(buf,1,size,out); fclose(in); fclose(out);
 if (strstr(buf,"bad")) return 4; for (;;) pause();
}`
	path := filepath.Join(root, "fake.c")
	if err = os.WriteFile(path, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(cc, "-o", o.SingBoxPath, path).CombinedOutput(); err != nil {
		t.Fatalf("compile fake core: %s: %v", out, err)
	}
	if err = os.MkdirAll(o.SingBoxDir, 0700); err != nil {
		t.Fatal(err)
	}
	body := `{"outbounds":[{"type":"direct","tag":"one"}]}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(body)) }))
	defer server.Close()
	ctx := context.Background()
	if err = SetRawConfigSource(ctx, o, server.URL, 0, ""); err != nil {
		t.Fatal(err)
	}
	if _, err = UpdateRawConfig(ctx, o, true); err != nil {
		t.Fatal(err)
	}
	if err = SetRawEnabled(ctx, o, true); err != nil {
		t.Fatal(err)
	}
	old := rawJoinRootCgroup
	rawJoinRootCgroup = func(int) error { return nil }
	defer func() { rawJoinRootCgroup = old }()
	if err = StartService(ctx, o); err != nil {
		t.Fatal(err)
	}
	defer StopService(ctx, o)
	first, err := ReadServiceState(o.StateFile)
	if err != nil || first.State != "running" || first.ReadyAt != 0 {
		t.Fatalf("wrong state: %+v %v", first, err)
	}
	seen, err := os.ReadFile(filepath.Join(o.SingBoxDir, "seen.json"))
	if err != nil || string(seen) != body {
		t.Fatalf("core received %q: %v", seen, err)
	}
	body = `{"outbounds":[{"type":"direct","tag":"two"}]}`
	if _, err = UpdateRawConfig(ctx, o, true); err != nil {
		t.Fatal(err)
	}
	second, err := ReadServiceState(o.StateFile)
	if err != nil || second.PID == first.PID || second.State != "running" {
		t.Fatalf("not restarted: %+v %v", second, err)
	}
	seen, err = os.ReadFile(filepath.Join(o.SingBoxDir, "seen.json"))
	if err != nil || !strings.Contains(string(seen), `"two"`) {
		t.Fatalf("new config not used: %s %v", seen, err)
	}
	body = `{"outbounds":[{"type":"direct","tag":"bad"}]}`
	if _, err = UpdateRawConfig(ctx, o, true); err == nil {
		t.Fatal("expected a startup failure")
	}
	_, rawPath, _ := rawPaths(o)
	config, err := os.ReadFile(rawPath)
	if err != nil || !strings.Contains(string(config), `"two"`) {
		t.Fatalf("old config not restored: %s %v", config, err)
	}
	state, err := ReadServiceState(o.StateFile)
	if err != nil || state.State != "running" {
		t.Fatalf("old service not restored: %+v %v", state, err)
	}
}

func TestRawSiteProjectionRemainsAvailableUntilStop(t *testing.T) {
	cc, err := exec.LookPath("cc")
	if err != nil {
		t.Skip("C compiler unavailable")
	}
	root := t.TempDir()
	o := newTestOptions(root)
	o.SingBoxPath = filepath.Join(root, "sing-box")
	source := `#include <stdio.h>
#include <string.h>
#include <unistd.h>
int main(int n, char **v) {
 if (n==4 && !strcmp(v[1],"check")) return access(v[3],R_OK)!=0;
 if (n!=5 || strcmp(v[1],"run")) return 2;
 sleep(2); FILE *in=fopen(v[4],"r"), *out=fopen("late-read","w");
 if (!in || !out) return 3; fputs("ok",out); fclose(in); fclose(out); for (;;) pause();
}`
	path := filepath.Join(root, "fake.c")
	if err := os.WriteFile(path, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(cc, "-o", o.SingBoxPath, path).CombinedOutput(); err != nil {
		t.Fatalf("compile: %s: %v", out, err)
	}
	if err := os.MkdirAll(o.SingBoxDir, 0700); err != nil {
		t.Fatal(err)
	}
	_, rawPath, _ := rawPaths(o)
	if err := os.WriteFile(rawPath, []byte(`{"outbounds":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := writeRawSettings(o, RawSettings{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	s := hotspot.DefaultSettings()
	s.Enabled = true
	if err := hotspot.SaveSettings(filepath.Join(paths.New(root).Config(), "hotspot", "site.json"), s); err != nil {
		t.Fatal(err)
	}
	old := rawJoinRootCgroup
	rawJoinRootCgroup = func(int) error { return nil }
	defer func() { rawJoinRootCgroup = old }()
	if err := StartService(t.Context(), o); err != nil {
		t.Fatal(err)
	}
	defer StopService(context.Background(), o)
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(o.SingBoxDir, "late-read")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("core could not open projected config after startup")
		}
		time.Sleep(25 * time.Millisecond)
	}
	if err := StopService(t.Context(), o); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(o.RuntimeDir, "hotspot-raw.json")); !os.IsNotExist(err) {
		t.Fatalf("projection remains after stop: %v", err)
	}
}
