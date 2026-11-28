package osm

import (
	"context"
	"strings"
	"time"

	"github.com/rs/zerolog"
)

// TurnRestriction retains the relation members in their OSM order.
type TurnRestriction struct {
	ID      int64
	From    []int64
	To      []int64
	ViaNode int64
	ViaWays []int64
	Tags    map[string]string
}

func parseRestriction(el element) (TurnRestriction, bool) {
	kind := el.Tags["type"]
	if kind != "restriction" && !strings.HasPrefix(kind, "restriction:") {
		return TurnRestriction{}, false
	}
	restriction := TurnRestriction{ID: el.ID, Tags: el.Tags}
	for _, member := range el.Members {
		if member.Ref == 0 {
			continue
		}
		switch {
		case member.Role == "from" && member.Type == "way":
			restriction.From = append(restriction.From, member.Ref)
		case member.Role == "to" && member.Type == "way":
			restriction.To = append(restriction.To, member.Ref)
		case member.Role == "via" && member.Type == "node":
			if restriction.ViaNode != 0 {
				return TurnRestriction{}, false
			}
			restriction.ViaNode = member.Ref
		case member.Role == "via" && member.Type == "way":
			restriction.ViaWays = append(restriction.ViaWays, member.Ref)
		}
	}
	return restriction, len(restriction.From) > 0 && len(restriction.To) > 0 &&
		((restriction.ViaNode != 0) != (len(restriction.ViaWays) > 0))
}

func upgradeRestrictionCache(ctx context.Context, cfg Config, cached *Data, logger *zerolog.Logger) *Data {
	if cached.TurnRestrictionsLoaded || len(cfg.OverpassURLs) == 0 {
		return cached
	}
	// A full snapshot keeps the road IDs and the restrictions from the same
	// OSM revision. A failed upgrade leaves the existing offline cache intact.
	ctx, stop := context.WithTimeout(ctx, 30*time.Second)
	defer stop()
	cfg.Attempts = 1
	if cfg.Timeout <= 0 || cfg.Timeout > 20*time.Second {
		cfg.Timeout = 20 * time.Second
	}
	fresh, err := fetchAny(ctx, cfg, logger)
	if err != nil {
		logger.Warn().Err(err).Msg("Не удалось обновить кэш OSM с запретами поворотов, используется сохранённый снимок")
		return cached
	}
	if err := WriteCache(cfg.CachePath, fresh); err != nil {
		logger.Warn().Err(err).Msg("Не удалось сохранить кэш OSM с запретами поворотов")
	}
	return fresh
}
