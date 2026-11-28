package helper

import (
	"encoding/json"
	"net/http"
)

// WriteJSON отдаёт value как JSON без кэширования в браузере.
func WriteJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(value)
}
