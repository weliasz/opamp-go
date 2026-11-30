package uisrv

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"

	"github.com/google/uuid"
)

var tableStoreDir = "./subpackage-tables"
var tableStoreMu sync.Mutex

func tablePath(r *http.Request) (string, error) {
	id, err := uuid.Parse(r.URL.Query().Get("instanceid"))
	if err != nil {
		return "", err
	}
	return filepath.Join(tableStoreDir, id.String()+".json"), nil
}
func loadSubpackageTable(w http.ResponseWriter, r *http.Request) {
	path, err := tablePath(r)
	if err != nil {
		http.Error(w, "Invalid agent ID", http.StatusBadRequest)
		return
	}
	tableStoreMu.Lock()
	defer tableStoreMu.Unlock()
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, "Cannot read saved table", http.StatusInternalServerError)
		return
	}
	if len(b) > 64<<10 || !json.Valid(b) {
		http.Error(w, "Invalid saved table", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(b)
}
func saveSubpackageTable(w http.ResponseWriter, r *http.Request) {
	path, err := tablePath(r)
	if err != nil {
		http.Error(w, "Invalid agent ID", http.StatusBadRequest)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	var rows []packageRow
	if err := dec.Decode(&rows); err != nil || rows == nil || len(rows) > 32 || dec.Decode(new(json.RawMessage)) != io.EOF {
		http.Error(w, "Expected an array of up to 32 package rows", http.StatusBadRequest)
		return
	}
	b, err := json.MarshalIndent(rows, "", "  ")
	if err != nil {
		http.Error(w, "Cannot encode table", http.StatusInternalServerError)
		return
	}
	b = append(b, '\n')
	tableStoreMu.Lock()
	defer tableStoreMu.Unlock()
	if err := os.MkdirAll(tableStoreDir, 0700); err != nil {
		http.Error(w, "Cannot create table directory", http.StatusInternalServerError)
		return
	}
	f, err := os.CreateTemp(tableStoreDir, ".table-*")
	if err != nil {
		http.Error(w, "Cannot save table", http.StatusInternalServerError)
		return
	}
	defer os.Remove(f.Name())
	_, writeErr := f.Write(b)
	if writeErr == nil {
		writeErr = f.Sync()
	}
	closeErr := f.Close()
	if writeErr != nil || closeErr != nil {
		http.Error(w, "Cannot save table", http.StatusInternalServerError)
		return
	}
	if err := os.Rename(f.Name(), path); err != nil {
		http.Error(w, "Cannot save table", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
