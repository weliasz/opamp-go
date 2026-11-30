package uisrv

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/open-telemetry/opamp-go/internal/examples/server/data"
	"github.com/open-telemetry/opamp-go/protobufs"
	"github.com/stretchr/testify/require"
)

func TestPackageStatusesShowAgentEffectiveConfigs(t *testing.T) {
	id := uuid.New()
	conn := &combinedConnection{}
	a := data.AllAgents.FindOrCreateAgent(data.InstanceId(id), conn)
	t.Cleanup(func() { data.AllAgents.RemoveConnection(conn) })
	a.UpdateStatus(&protobufs.AgentToServer{SequenceNum: 1, EffectiveConfig: &protobufs.EffectiveConfig{ConfigMap: &protobufs.AgentConfigMap{ConfigMap: map[string]*protobufs.AgentConfigObject{
		"splunk_ta:TA": {Role: "addon-config", ContentType: "text/yaml", Body: []byte("[install]\nstate = disabled\n<script>unsafe</script>")},
		"":             {ContentType: "text/yaml", Body: []byte("service: {}")},
	}}}}, &protobufs.ServerToAgent{})
	a.UpdateStatus(&protobufs.AgentToServer{SequenceNum: 2}, &protobufs.ServerToAgent{})
	w := httptest.NewRecorder()
	renderAgent(w, httptest.NewRequest(http.MethodGet, "/agent?instanceid="+id.String(), nil))
	require.Equal(t, http.StatusOK, w.Code)
	body := w.Body.String()
	section := body[strings.Index(body, "<summary><h3>Package Statuses</h3></summary>"):]
	require.Contains(t, section, "Effective configuration reported by agent")
	require.Contains(t, section, "splunk_ta:TA")
	require.Contains(t, section, "addon-config")
	require.Contains(t, section, "text/yaml")
	require.Contains(t, section, "state = disabled")
	require.Contains(t, section, "&lt;script&gt;unsafe&lt;/script&gt;")
	require.Contains(t, section, "(default)")
	require.Contains(t, section, "service: {}")
	require.Less(t, strings.Index(section, "(default)"), strings.Index(section, "splunk_ta:TA"))
	a.UpdateStatus(&protobufs.AgentToServer{SequenceNum: 3, EffectiveConfig: &protobufs.EffectiveConfig{ConfigMap: &protobufs.AgentConfigMap{ConfigMap: map[string]*protobufs.AgentConfigObject{}}}}, &protobufs.ServerToAgent{})
	w = httptest.NewRecorder()
	renderAgent(w, httptest.NewRequest(http.MethodGet, "/agent?instanceid="+id.String(), nil))
	require.Contains(t, w.Body.String(), "The agent reported an empty effective configuration.")
	require.NotContains(t, w.Body.String(), "state = disabled")
}
