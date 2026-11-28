// Package tile — растровый тайл карты и его срок годности в кэше.
package tile

import (
	"fmt"
	"time"
)

// Coord — адрес тайла Web Mercator.
type Coord struct{ Z, X, Y int }

func (c Coord) String() string { return fmt.Sprintf("%d/%d/%d", c.Z, c.X, c.Y) }

// Source — откуда взят тайл.
type Source string

const (
	FromCache    Source = "hit"
	FromUpstream Source = "miss"
	// FromStale — устаревший тайл из кэша: перепроверяется в фоне или upstream недоступен
	FromStale Source = "stale"
	// FromBypass — максимальный масштаб: взят с сервера тайлов, на сервере не сохраняется
	FromBypass Source = "bypass"
)

// Tile — тайл и до какого времени его можно кэшировать.
type Tile struct {
	Data    []byte
	Expires time.Time
	Source  Source
}

// Meta — срок годности тайла и данные для условного запроса к upstream.
type Meta struct {
	Expires      time.Time `json:"expires"`
	ETag         string    `json:"etag,omitempty"`
	LastModified string    `json:"last_modified,omitempty"`
	FetchedAt    time.Time `json:"fetched_at"`
}
