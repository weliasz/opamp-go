package uisrv

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

type pickerEntry struct {
	name, body string
	kind       byte
}

func pickerArchive(t *testing.T, entries ...pickerEntry) []byte {
	t.Helper()
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		require.NoError(t, tw.WriteHeader(&tar.Header{Name: e.name, Typeflag: e.kind, Mode: 0644, Size: int64(len(e.body))}))
		_, err := tw.Write([]byte(e.body))
		require.NoError(t, err)
	}
	require.NoError(t, tw.Close())
	require.NoError(t, gz.Close())
	return b.Bytes()
}
func TestTAArchivePicker(t *testing.T) {
	dir := t.TempDir()
	archive := pickerArchive(t, pickerEntry{name: "./Splunk_TA_nix/default/app.conf", body: "[id]\nversion = old\n[launcher]\nversion = 10.3.4\n", kind: tar.TypeReg})
	require.NoError(t, os.WriteFile(filepath.Join(dir, "some package.spl"), archive, 0600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "broken.tgz"), []byte("bad"), 0600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "ignored.txt"), []byte("a"), 0600))
	if err := os.Symlink(filepath.Join(dir, "some package.spl"), filepath.Join(dir, "link.tgz")); err != nil {
		t.Log(err)
	}
	w := httptest.NewRecorder()
	availableTAArchives(dir, "http://10.236.6.25:8000")(w, httptest.NewRequest(http.MethodGet, "/available_ta_archives", nil))
	require.Equal(t, http.StatusOK, w.Code)
	var opts []taArchiveOption
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &opts))
	require.Len(t, opts, 2)
	require.Equal(t, "broken.tgz", opts[0].File)
	require.NotEmpty(t, opts[0].Error)
	require.Equal(t, "splunk_ta:Splunk_TA_nix", opts[1].Name)
	require.Equal(t, "10.3.4", opts[1].Version)
	require.Equal(t, "http://10.236.6.25:8000/some%20package.spl", opts[1].DownloadURL)
	for _, entries := range [][]pickerEntry{{{name: "TA/../escape", kind: tar.TypeReg}}, {{name: "TA/a", kind: tar.TypeReg}, {name: "Other/b", kind: tar.TypeReg}}, {{name: "TA/link", kind: tar.TypeSymlink}}} {
		_, _, err := taArchiveMetadata(bytes.NewReader(pickerArchive(t, entries...)))
		require.Error(t, err)
	}
	_, version, err := taArchiveMetadata(bytes.NewReader(pickerArchive(t, pickerEntry{name: "TA/default/app.conf", kind: tar.TypeReg, body: "[id]\nversion = 1.2.0\n"})))
	require.NoError(t, err)
	require.Equal(t, "1.2.0", version)
	_, version, err = taArchiveMetadata(bytes.NewReader(pickerArchive(t, pickerEntry{name: "TA/file", kind: tar.TypeReg})))
	require.NoError(t, err)
	require.Empty(t, version)
	w = httptest.NewRecorder()
	availableTAArchives(dir, "")(w, httptest.NewRequest(http.MethodGet, "/available_ta_archives", nil))
	require.Equal(t, http.StatusServiceUnavailable, w.Code)
}
