package uisrv

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/open-telemetry/opamp-go/internal/examples/server/data"
	"github.com/open-telemetry/opamp-go/protobufs"
	"github.com/stretchr/testify/require"
)

type combinedConnection struct {
	messages []*protobufs.ServerToAgent
	err      error
}

func (*combinedConnection) Connection() net.Conn { return nil }
func (*combinedConnection) Disconnect() error    { return nil }
func (c *combinedConnection) Send(_ context.Context, m *protobufs.ServerToAgent) error {
	if c.err != nil {
		return c.err
	}
	c.messages = append(c.messages, m)
	return nil
}

func TestSendSubpackagesOneMessage(t *testing.T) {
	client := &http.Client{Transport: packageDownloadTransport(func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.URL.Path, ".sha256") {
			return &http.Response{StatusCode: 404, Body: http.NoBody, Header: make(http.Header)}, nil
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("TA")), Header: make(http.Header)}, nil
	})}
	gen := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/prepare_subpackages", strings.NewReader(`[{"name":"splunk_ta:TA","version":"1","downloadUrl":"https://example.test/ta.tgz","enabled":false}]`))
	req.Header.Set("Content-Type", "application/json")
	prepareSubpackages(client)(gen, req)
	require.Equal(t, http.StatusOK, gen.Code)
	var messages map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(gen.Body.Bytes(), &messages))
	conn := &combinedConnection{}
	uid := uuid.New()
	agent := data.AllAgents.FindOrCreateAgent(data.InstanceId(uid), conn)
	t.Cleanup(func() { data.AllAgents.RemoveConnection(conn) })
	agent.UpdateStatus(&protobufs.AgentToServer{SequenceNum: 1}, &protobufs.ServerToAgent{})
	form := url.Values{"instanceid": {uid.String()}, "packages_available": {string(messages["packagesAvailable"])}, "remote_config_json": {string(messages["agentRemoteConfig"])}}
	send := func() *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, "/send_subpackages", strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		sendSubpackages(w, r)
		return w
	}
	w := send()
	require.Equal(t, http.StatusSeeOther, w.Code, w.Body.String())
	require.Len(t, conn.messages, 1)
	msg := conn.messages[0]
	require.Equal(t, uid[:], msg.InstanceUid)
	require.NotNil(t, msg.PackagesAvailable.Packages["splunk_ta:TA"])
	require.Equal(t, "[install]\nstate = disabled\n", string(msg.RemoteConfig.Config.ConfigMap["splunk_ta:TA"].Body))
	form.Set("remote_config_json", strings.Replace(form.Get("remote_config_json"), "addon-config", "wrong", 1))
	require.Equal(t, http.StatusBadRequest, send().Code)
	require.Len(t, conn.messages, 1)
	form.Set("remote_config_json", string(messages["agentRemoteConfig"]))
	conn.err = errors.New("disconnected")
	require.Equal(t, http.StatusConflict, send().Code)
	require.Len(t, conn.messages, 1)
}
