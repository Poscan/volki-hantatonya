#!/usr/bin/env bash
set -euo pipefail

command=${1:-}
data_dir=${2:-data/osrm-surgut}
image=ghcr.io/project-osrm/osrm-backend:v26.6.1-amd64-alpine
mkdir -p "$data_dir"
data_dir=$(cd "$data_dir" && pwd -P)

run_osrm() {
    docker run --rm --platform linux/amd64 "$@"
}

case "$command" in
    fetch)
        if [[ -e "$data_dir/surgut.osm" ]]; then
            echo "Уже существует: $data_dir/surgut.osm" >&2
            exit 1
        fi
        tmp=$(mktemp "$data_dir/.surgut.XXXXXX")
        trap 'rm -f "$tmp"' EXIT
        # С запасом вокруг bbox приложения, чтобы граф включал подъезды к городу.
        # complete ways и ограничения поворотов вместе со всеми их членами.
        date_clause=
        if [[ -n ${OSRM_OSM_DATE:-} ]]; then
            if [[ ! $OSRM_OSM_DATE =~ ^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z$ ]]; then
                echo 'OSRM_OSM_DATE: ожидается YYYY-MM-DDTHH:MM:SSZ' >&2
                exit 1
            fi
            date_clause="[date:\"$OSRM_OSM_DATE\"]"
        fi
        query="[out:xml][timeout:75]${date_clause};"
        query+='way["highway"](61.205,73.24,61.325,73.60)->.roads;'
        query+='rel(bw.roads)["type"="restriction"]->.restrictions;(.roads;.restrictions;);(._;>>;);out meta;'
        curl --fail --silent --show-error --compressed --get --retry 2 --max-time 150 \
            --data-urlencode "data=$query" \
            "${OSRM_OVERPASS_URL:-https://maps.mail.ru/osm/tools/overpass/api/interpreter}" -o "$tmp"
        python3 - "$tmp" <<'PY'
import sys
import xml.etree.ElementTree as ET

root = ET.parse(sys.argv[1]).getroot()
if root.tag != "osm" or root.find("remark") is not None or root.find("way") is None or root.find("node") is None:
    sys.exit("Overpass не вернул полный OSM XML с дорогами")
meta = root.find("meta")
if meta is not None:
    print(f"Состояние базы Overpass {meta.get('osm_base', 'неизвестно')}")
PY
        mv "$tmp" "$data_dir/surgut.osm"
        (cd "$data_dir" && shasum -a 256 surgut.osm > surgut.osm.sha256)
        ;;
    prepare)
        if [[ -e "$data_dir/graph" ]]; then
            echo "Уже существует: $data_dir/graph. Укажите другой каталог для новой сборки." >&2
            exit 1
        fi
        if [[ -f "$data_dir/surgut.osm.sha256" ]]; then
            (cd "$data_dir" && shasum -a 256 -c surgut.osm.sha256)
        fi
        stage=$(mktemp -d "$data_dir/.graph.XXXXXX")
        trap 'if [[ -d "$stage" ]]; then rm -rf "$stage"; fi' EXIT
        cp "$data_dir/surgut.osm" "$stage/surgut.osm"
        if [[ -n ${OSRM_BIN_DIR:-} ]]; then
            "$OSRM_BIN_DIR/osrm-extract" -p "${OSRM_CAR_PROFILE:?Укажите путь к car.lua из OSRM 26.6.1}" "$stage/surgut.osm"
            "$OSRM_BIN_DIR/osrm-partition" "$stage/surgut.osrm"
            "$OSRM_BIN_DIR/osrm-customize" "$stage/surgut.osrm"
        else
            mount="type=bind,source=$stage,target=/data"
            run_osrm --mount "$mount" "$image" osrm-extract -p /opt/car.lua /data/surgut.osm
            run_osrm --mount "$mount" "$image" osrm-partition /data/surgut.osrm
            run_osrm --mount "$mount" "$image" osrm-customize /data/surgut.osrm
        fi
        rm "$stage/surgut.osm"
        mv "$stage" "$data_dir/graph"
        ;;
    serve)
        if [[ -n ${OSRM_BIN_DIR:-} ]]; then
            exec "$OSRM_BIN_DIR/osrm-routed" --ip 127.0.0.1 --port "${OSRM_PORT:-5055}" \
                --algorithm mld --max-matching-size 100 "$data_dir/graph/surgut.osrm"
        fi
        run_osrm -p "127.0.0.1:${OSRM_PORT:-5055}:5000" \
            --mount "type=bind,source=$data_dir/graph,target=/data,readonly" \
            "$image" osrm-routed --algorithm mld --max-matching-size 100 /data/surgut.osrm
        ;;
    *)
        echo "Использование: $0 {fetch|prepare|serve} [каталог данных]" >&2
        exit 2
        ;;
esac
