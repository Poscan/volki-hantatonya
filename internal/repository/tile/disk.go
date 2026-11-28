// Package tile — тайлы карты на диске: {dir}/{z}/{x}/{y}.png и метаданные рядом в .json.
package tile

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	tilemodel "surgut-transit/internal/model/tile"
)

type DiskRepository struct {
	dir string
}

// NewDiskRepository — кэш в каталоге dir; каталог создаётся, если его нет.
func NewDiskRepository(dir string) (*DiskRepository, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("tiles cache dir: %w", err)
	}

	return &DiskRepository{dir: dir}, nil
}

// Has — тайл лежит на диске (свежий или нет).
func (r *DiskRepository) Has(t tilemodel.Coord) bool {
	_, err := os.Stat(r.path(t, ".png"))

	return err == nil
}

// Find — тайл и его метаданные. Битые или отсутствующие метаданные — пустые:
// такой тайл считается устаревшим и перепроверится.
func (r *DiskRepository) Find(t tilemodel.Coord) ([]byte, tilemodel.Meta, error) {
	data, err := os.ReadFile(r.path(t, ".png"))
	if err != nil {
		return nil, tilemodel.Meta{}, err
	}
	var m tilemodel.Meta
	if raw, err := os.ReadFile(r.path(t, ".json")); err == nil && json.Unmarshal(raw, &m) == nil {
		return data, m, nil
	}

	return data, tilemodel.Meta{}, nil
}

// Save сохраняет тайл и метаданные.
func (r *DiskRepository) Save(t tilemodel.Coord, data []byte, m tilemodel.Meta) error {
	if err := os.MkdirAll(filepath.Dir(r.path(t, ".png")), 0o755); err != nil {
		return err
	}
	if err := writeAtomic(r.path(t, ".png"), data); err != nil {
		return err
	}

	return r.SaveMeta(t, m)
}

// SaveMeta обновляет только метаданные (тайл не изменился).
func (r *DiskRepository) SaveMeta(t tilemodel.Coord, m tilemodel.Meta) error {
	raw, err := json.Marshal(m)
	if err != nil {
		return err
	}

	return writeAtomic(r.path(t, ".json"), raw)
}

func (r *DiskRepository) path(t tilemodel.Coord, ext string) string {
	return filepath.Join(r.dir, strconv.Itoa(t.Z), strconv.Itoa(t.X), strconv.Itoa(t.Y)+ext)
}

// writeAtomic пишет во временный файл и переименовывает: прерванная запись
// не оставит битый тайл.
func writeAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer func() { _ = os.Remove(name) }()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()

		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}

	return os.Rename(name, path)
}
