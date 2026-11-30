package module

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/Fanju6/NetProxy-Magisk/src/native/netproxy/internal/logfile"
)

// ExportLogBundle 原子写出所有日志及轮转文件，不包含配置或其他诊断数据。
func ExportLogBundle(options Options, destination string) error {
	if strings.TrimSpace(destination) == "" {
		return errors.New("日志包路径不能为空")
	}
	target, err := inspectExportTarget(destination)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(destination), 0o700); err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(destination), ".netproxy-logs-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	archiveErr := writeLogBundle(options, file)
	if err := errors.Join(archiveErr, file.Sync(), file.Close()); err != nil {
		return err
	}
	if err := applyExportTargetMetadata(file.Name(), target); err != nil {
		return err
	}
	return os.Rename(file.Name(), destination)
}

func writeLogBundle(options Options, output io.Writer) (err error) {
	archive := zip.NewWriter(output)
	defer func() { err = errors.Join(err, archive.Close()) }()
	for _, kind := range []string{"core", "service", "config", "mitm"} {
		path, err := LogFile(options, kind)
		if err != nil {
			return err
		}
		for index := 0; index <= logfile.BackupCount; index++ {
			source := path
			if index > 0 {
				source = fmt.Sprintf("%s.%d", path, index)
			}
			content, err := readLogSnapshot(source)
			if errors.Is(err, os.ErrNotExist) {
				if index > 0 {
					continue
				}
				content = nil
			} else if err != nil {
				return fmt.Errorf("读取 %s 失败: %w", filepath.Base(source), err)
			}
			header := &zip.FileHeader{Name: "logs/" + filepath.Base(source), Method: zip.Deflate}
			header.SetMode(0o600)
			entry, err := archive.CreateHeader(header)
			if err != nil {
				return err
			}
			if _, err := io.WriteString(entry, logfile.RedactText(string(content))); err != nil {
				return err
			}
		}
	}
	return nil
}

func readLogSnapshot(path string) ([]byte, error) {
	entry, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !entry.Mode().IsRegular() {
		return nil, errors.New("日志源不是普通文件")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("日志源不是普通文件")
	}
	return io.ReadAll(io.LimitReader(file, info.Size()))
}
