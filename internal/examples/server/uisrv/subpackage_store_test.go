package uisrv

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestSubpackageTablePersistence(t *testing.T) {
	prev := tableStoreDir
	tableStoreDir = filepath.Join(t.TempDir(), "saved")
	t.Cleanup(func() { tableStoreDir = prev })
	id := uuid.NewString()
	url := "/subpackage_table?instanceid=" + id
	load := func(u string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		loadSubpackageTable(w, httptest.NewRequest(http.MethodGet, u, nil))
		return w
	}
	save := func(u, body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		saveSubpackageTable(w, httptest.NewRequest(http.MethodPut, u, strings.NewReader(body)))
		return w
	}
	require.Equal(t, http.StatusNotFound, load(url).Code)
	input := `[{"name":"splunk_ta:TA","version":"10.3.4","downloadUrl":"https://example.test/a.tgz","enabled":false}]`
	require.Equal(t, http.StatusNoContent, save(url, input).Code)
	stat, err := os.Stat(filepath.Join(tableStoreDir, id+".json"))
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0600), stat.Mode().Perm())
	body := load(url)
	require.Equal(t, http.StatusOK, body.Code)
	require.JSONEq(t, input, body.Body.String())
	require.Equal(t, http.StatusNotFound, load("/subpackage_table?instanceid="+uuid.NewString()).Code)
	require.Equal(t, http.StatusBadRequest, save("/subpackage_table?instanceid=../../bad", input).Code)
	require.Equal(t, http.StatusBadRequest, save(url, `[{"enabled":"no"}]`).Code)
	require.JSONEq(t, input, load(url).Body.String())
	require.Equal(t, http.StatusNoContent, save(url, `[]`).Code)
	require.JSONEq(t, `[]`, load(url).Body.String())
}
