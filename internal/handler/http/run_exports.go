package http

import (
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"

	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"

	"surgut-transit/internal/service/assessment"
)

func (d *Demo) registerRunExports(mux *runtime.ServeMux) error {
	const runs = "/api/v1/demo/runs"
	if err := mux.HandlePath(http.MethodGet, runs, d.listRuns); err != nil {
		return err
	}
	if err := mux.HandlePath(http.MethodGet, runs+"/{run_id}", d.getRun); err != nil {
		return err
	}
	return mux.HandlePath(http.MethodGet, runs+"/{run_id}/export", d.exportRun)
}

func (d *Demo) listRuns(w http.ResponseWriter, _ *http.Request, _ map[string]string) {
	runs, err := d.runs.List()
	if err != nil {
		d.log.Error().Err(err).Msg("Не удалось прочитать историю прогонов")
		http.Error(w, "Не удалось прочитать историю прогонов", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(struct {
		Runs []assessment.RunSummary `json:"runs"`
	}{Runs: runs})
}

func (d *Demo) getRun(w http.ResponseWriter, _ *http.Request, path map[string]string) {
	d.writeRun(w, path["run_id"], "json", false)
}

func (d *Demo) exportRun(w http.ResponseWriter, r *http.Request, path map[string]string) {
	format := r.URL.Query().Get("format")
	if format == "" {
		format = "json"
	}
	if format != "json" && format != "csv" {
		http.Error(w, "Формат экспорта должен быть json или csv", http.StatusBadRequest)
		return
	}
	d.writeRun(w, path["run_id"], format, true)
}

func (d *Demo) writeRun(w http.ResponseWriter, id, format string, attachment bool) {
	// A run ID becomes readable as soon as its terminal snapshot is published.
	w.Header().Set("Cache-Control", "no-store")
	run, err := d.runs.Get(id)
	if errors.Is(err, fs.ErrNotExist) {
		http.Error(w, "Завершённый прогон не найден", http.StatusNotFound)
		return
	}
	if err != nil {
		d.log.Error().Err(err).Str("run_id", id).Msg("Не удалось прочитать прогон")
		http.Error(w, "Не удалось прочитать прогон", http.StatusInternalServerError)
		return
	}
	if attachment {
		w.Header().Set("Content-Disposition", "attachment; filename=\"run-"+run.ID+"."+format+"\"")
	}
	if format == "csv" {
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		err = writeRunCSV(w, run)
	} else {
		w.Header().Set("Content-Type", "application/json")
		err = json.NewEncoder(w).Encode(run)
	}
	if err != nil {
		d.log.Error().Err(err).Str("run_id", id).Str("format", format).Msg("Не удалось отправить прогон")
	}
}
