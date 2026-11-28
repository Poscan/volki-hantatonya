package service

import (
	"context"

	tileclient "surgut-transit/internal/client/tile"
	tilemodel "surgut-transit/internal/model/tile"
)

// TileClient — сервер растровых тайлов.
type TileClient interface {
	// Fetch скачивает тайл; prev — метаданные закэшированного тайла для условного запроса
	Fetch(ctx context.Context, t tilemodel.Coord, prev *tilemodel.Meta) (*tileclient.Response, error)
}
