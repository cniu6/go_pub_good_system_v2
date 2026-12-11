//go:build !windows

package file

import (
	"os"
	"path/filepath"
)

// replaceFile 在 Unix 上 rename 可原子覆盖现有目标；随后同步目录元数据，保证断电后重命名持久化。
func replaceFile(source, target string) error {
	if err := os.Rename(source, target); err != nil {
		return err
	}
	dir, err := os.Open(filepath.Dir(target))
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}
