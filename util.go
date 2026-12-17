package main

import (
	"encoding/json"
	"os"
)

// jsonWriteFile 先写临时文件再改名，配置文件不会写一半
func jsonWriteFile(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
