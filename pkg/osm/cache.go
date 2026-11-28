package osm

import (
	"bufio"
	"compress/gzip"
	"encoding/gob"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// cacheMagic — сигнатура файла кэша; cacheVersion меняется при смене формата,
// старый файл тогда игнорируется и дороги выгружаются заново.
const (
	cacheMagic   = "STOSMBIN"
	cacheVersion = uint32(3)
)

// cacheFile — содержимое бинарного кэша. Узлы хранятся срезом: gob пишет его
// компактнее и читает быстрее, чем map.
type cacheFile struct {
	Version                uint32
	Timestamp              string
	Nodes                  []Node
	Ways                   []Way
	Stops                  []Stop
	Routes                 []Route
	TrafficSignals         []Node
	TrafficSignalsLoaded   bool
	TurnRestrictions       []TurnRestriction
	TurnRestrictionsLoaded bool
}

// WriteCache сохраняет дорожную сеть в бинарный файл (gob + gzip).
// Запись идёт во временный файл с переименованием: прерванная запись не оставит битый кэш.
func WriteCache(path string, data *Data) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}

	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer func() { _ = os.Remove(tmpPath) }()

	if err := encodeCache(tmp, data); err != nil {
		_ = tmp.Close()

		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()

		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}

	return os.Rename(tmpPath, path)
}

func encodeCache(w io.Writer, data *Data) error {
	bw := bufio.NewWriter(w)
	if _, err := bw.WriteString(cacheMagic); err != nil {
		return err
	}
	zw, err := gzip.NewWriterLevel(bw, gzip.BestSpeed)
	if err != nil {
		return err
	}

	file := cacheFile{
		Version: cacheVersion, Timestamp: data.Timestamp, Nodes: make([]Node, 0, len(data.Nodes)),
		Ways: data.Ways, Stops: data.Stops, Routes: data.Routes,
		TrafficSignals: data.TrafficSignals, TrafficSignalsLoaded: data.TrafficSignalsLoaded,
		TurnRestrictions: data.TurnRestrictions, TurnRestrictionsLoaded: data.TurnRestrictionsLoaded,
	}
	for _, n := range data.Nodes {
		file.Nodes = append(file.Nodes, n)
	}
	if err := gob.NewEncoder(zw).Encode(&file); err != nil {
		return err
	}
	if err := zw.Close(); err != nil {
		return err
	}

	return bw.Flush()
}

// ReadCache читает дорожную сеть из бинарного файла. Если файла нет,
// ошибка оборачивает os.ErrNotExist.
func ReadCache(path string) (*Data, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()

	br := bufio.NewReader(f)
	magic := make([]byte, len(cacheMagic))
	if _, err := io.ReadFull(br, magic); err != nil || string(magic) != cacheMagic {
		return nil, errors.New("not a road cache file")
	}
	zr, err := gzip.NewReader(br)
	if err != nil {
		return nil, fmt.Errorf("gzip: %w", err)
	}
	defer func() { _ = zr.Close() }()

	var file cacheFile
	if err := gob.NewDecoder(zr).Decode(&file); err != nil {
		return nil, fmt.Errorf("decode: %w", err)
	}
	if file.Version != cacheVersion {
		return nil, fmt.Errorf("cache version %d, want %d", file.Version, cacheVersion)
	}
	if len(file.Ways) == 0 {
		return nil, errors.New("cache has no roads")
	}

	data := &Data{
		Nodes: make(map[int64]Node, len(file.Nodes)), Ways: file.Ways, Stops: file.Stops,
		Routes: file.Routes, Timestamp: file.Timestamp,
		TrafficSignals: file.TrafficSignals, TrafficSignalsLoaded: file.TrafficSignalsLoaded,
		TurnRestrictions: file.TurnRestrictions, TurnRestrictionsLoaded: file.TurnRestrictionsLoaded,
	}
	for _, n := range file.Nodes {
		data.Nodes[n.ID] = n
	}

	return data, nil
}
