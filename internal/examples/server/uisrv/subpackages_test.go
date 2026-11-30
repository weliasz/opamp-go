package uisrv

import (
	"crypto/sha256"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/open-telemetry/opamp-go/protobufs"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

func TestPrepareSubpackages(t *testing.T) {
	client := &http.Client{Transport: packageDownloadTransport(func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.URL.Path, ".sha256") {
			return &http.Response{StatusCode: 404, Body: http.NoBody, Header: make(http.Header)}, nil
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("archive")), Header: make(http.Header)}, nil
	})}
	handler := prepareSubpackages(client)
	send := func(input string) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, "/prepare_subpackages", strings.NewReader(input))
		r.Header.Set("Content-Type", "application/json")
		handler(w, r)
		return w
	}
	rows := `[{"name":"splunk_ta:one","version":"1","downloadUrl":"https://example.test/one.tgz","enabled":true},{"name":"splunk_ta:two","version":"2","downloadUrl":"https://example.test/two.tgz","enabled":false}]`
	w := send(rows)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var messages map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &messages))
	var offer protobufs.PackagesAvailable
	require.NoError(t, protojson.Unmarshal(messages["packagesAvailable"], &offer))
	require.Len(t, offer.Packages, 2)
	sum := sha256.Sum256([]byte("archive"))
	require.Equal(t, sum[:], offer.Packages["splunk_ta:one"].File.ContentHash)
	require.Len(t, offer.AllPackagesHash, 32)
	var config protobufs.AgentRemoteConfig
	require.NoError(t, protojson.Unmarshal(messages["agentRemoteConfig"], &config))
	for name, state := range map[string]string{"splunk_ta:one": "enabled", "splunk_ta:two": "disabled"} {
		entry := config.Config.ConfigMap[name]
		require.Equal(t, "addon-config", entry.Role)
		require.Equal(t, "text/yaml", entry.ContentType)
		require.Equal(t, "[install]\nstate = "+state+"\n", string(entry.Body))
	}
	raw, err := (proto.MarshalOptions{Deterministic: true}).Marshal(config.Config)
	require.NoError(t, err)
	configHash := sha256.Sum256(raw)
	require.Equal(t, configHash[:], config.ConfigHash)
	second := send(strings.Replace(rows, `"enabled":true`, `"enabled":false`, 1))
	require.Equal(t, http.StatusOK, second.Code)
	var next map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(second.Body.Bytes(), &next))
	var changed protobufs.AgentRemoteConfig
	require.NoError(t, protojson.Unmarshal(next["agentRemoteConfig"], &changed))
	require.NotEqual(t, config.ConfigHash, changed.ConfigHash)
	var same protobufs.PackagesAvailable
	require.NoError(t, protojson.Unmarshal(next["packagesAvailable"], &same))
	require.Equal(t, offer.AllPackagesHash, same.AllPackagesHash)
	require.Equal(t, http.StatusBadRequest, send(`[{"name":"file:x","version":"1","downloadUrl":"https://example.test/x"}]`).Code)
	require.Equal(t, http.StatusBadRequest, send(`[{"name":"splunk_ta:one","version":"1","downloadUrl":"https://example.test/x"},{"name":"splunk_ta:one","version":"2","downloadUrl":"https://example.test/y"}]`).Code)
	empty := send(`[]`)
	require.Equal(t, http.StatusOK, empty.Code)
	require.NoError(t, json.Unmarshal(empty.Body.Bytes(), &messages))
	require.NoError(t, protojson.Unmarshal(messages["agentRemoteConfig"], &config))
	require.Empty(t, config.Config.ConfigMap)
}
