// Package building — кэш зданий на диске: GeoJSON, сжатый gzip.
package building

import (
	"os"
	"path/filepath"
)

type DiskRepository struct {
	path string
}

func NewDiskRepository(path string) *DiskRepository {
	return &DiskRepository{path: path}
}

// Find — сжатый GeoJSON; ошибка с os.ErrNotExist — кэша нет.
func (r *DiskRepository) Find() ([]byte, error) {
	return os.ReadFile(r.path)
}

// Save пишет во временный файл с переименованием: прерванная запись не оставит битый кэш.
func (r *DiskRepository) Save(data []byte) error {
	if err := os.MkdirAll(filepath.Dir(r.path), 0o755); err != nil {
		return err
	}
	tmp := r.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}

	return os.Rename(tmp, r.path)
}
