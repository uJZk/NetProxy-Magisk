package main

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	json "encoding/json/v2"

	moduleapp "github.com/Fanju6/NetProxy-Magisk/src/native/netproxy/internal/module"
)

func TestLogsBundleCommand(t *testing.T) {
	options := moduleapp.NewOptions(t.TempDir())
	if err := os.MkdirAll(options.LogDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(options.LogDir, "mitm.log"), []byte("test log\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	capture, err := os.CreateTemp(t.TempDir(), "stdout-")
	if err != nil {
		t.Fatal(err)
	}
	defer capture.Close()
	previous := os.Stdout
	os.Stdout = capture
	defer func() { os.Stdout = previous }()
	destination := filepath.Join(t.TempDir(), "logs.zip")
	if err := (&cli{options: options}).logs(context.Background(), []string{"bundle", destination}); err != nil {
		t.Fatal(err)
	}
	payload, err := os.ReadFile(capture.Name())
	if err != nil {
		t.Fatal(err)
	}
	var response struct {
		OK   bool   `json:"ok"`
		Code string `json:"code"`
		Data struct {
			Path string `json:"path"`
		} `json:"data"`
	}
	if err := json.Unmarshal(payload, &response); err != nil {
		t.Fatal(err)
	}
	if !response.OK || response.Code != "logs.bundled" || response.Data.Path != destination {
		t.Fatalf("导出结果错误: %s", payload)
	}
	archive, err := zip.OpenReader(destination)
	if err != nil {
		t.Fatal(err)
	}
	defer archive.Close()
	found := false
	for _, item := range archive.File {
		found = found || strings.HasSuffix(item.Name, "/mitm.log")
	}
	if !found {
		t.Fatal("导出包缺少 MITM 日志")
	}
	if err := (&cli{options: options}).logs(context.Background(), []string{"bundle"}); err == nil {
		t.Fatal("缺少导出路径时应报错")
	}
}
