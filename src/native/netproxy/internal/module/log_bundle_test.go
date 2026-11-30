package module

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLogBundleIncludesAllLogsAndRotationsRedacted(t *testing.T) {
	options := NewOptions(t.TempDir())
	if err := os.MkdirAll(options.LogDir, 0o700); err != nil {
		t.Fatal(err)
	}
	large := strings.Repeat("普通日志内容\n", 150000)
	files := map[string]string{
		"sing-box.log":   "BEGIN\n" + large + "END\n",
		"sing-box.log.1": "rotated core\n",
		"service.log":    `{ "headers": { "private-header": "sensitive-value" }, "token": "secret-token" }`,
		"service.log.2":  "Authorization: Bearer secret-bearer\n",
		"mitm.log":       "请求 https://example.test/?token=secret-url\n",
		"config.log.1":   "old config update\n",
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(options.LogDir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(options.LogDir, "unrelated.log"), []byte("not included"), 0o600); err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	if err := writeLogBundle(options, &output); err != nil {
		t.Fatal(err)
	}
	archive, err := zip.NewReader(bytes.NewReader(output.Bytes()), int64(output.Len()))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, item := range archive.File {
		reader, err := item.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(reader)
		_ = reader.Close()
		if err != nil {
			t.Fatal(err)
		}
		got[item.Name] = string(data)
		for _, secret := range []string{"secret-token", "secret-bearer", "sensitive-value", "secret-url", "example.test"} {
			if strings.Contains(string(data), secret) {
				t.Fatalf("%s 泄露 %s", item.Name, secret)
			}
		}
	}
	for name := range files {
		if _, ok := got["logs/"+name]; !ok {
			t.Errorf("缺少 %s", name)
		}
	}
	if got["logs/sing-box.log"] != files["sing-box.log"] {
		t.Fatal("大日志内容被截断")
	}
	if _, ok := got["logs/config.log"]; !ok {
		t.Fatal("缺失日志类型未提供空文件")
	}
	if len(got) != 7 {
		t.Fatalf("ZIP 条目数量错误: %d", len(got))
	}
}

func TestLogBundleFailurePreservesDestination(t *testing.T) {
	options := NewOptions(t.TempDir())
	if err := os.MkdirAll(filepath.Join(options.LogDir, "service.log"), 0o700); err != nil {
		t.Fatal(err)
	}
	destination := filepath.Join(options.ModuleDir, "logs.zip")
	if err := os.WriteFile(destination, []byte("previous"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ExportLogBundle(options, destination); err == nil {
		t.Fatal("非法日志源未报错")
	}
	got, err := os.ReadFile(destination)
	if err != nil || string(got) != "previous" {
		t.Fatalf("已有文件被破坏: %q %v", got, err)
	}
	matches, err := filepath.Glob(filepath.Join(options.ModuleDir, ".netproxy-logs-*"))
	if err != nil || len(matches) != 0 {
		t.Fatalf("临时文件未清理: %v %v", matches, err)
	}
}

func TestLogBundleReportsZipFinalizationFailure(t *testing.T) {
	failure := errors.New("模拟 ZIP 输出失败")
	if err := writeLogBundle(NewOptions(t.TempDir()), &limitedArchiveWriter{remaining: 10, failure: failure}); !errors.Is(err, failure) {
		t.Fatalf("未报告输出错误: %v", err)
	}
}
