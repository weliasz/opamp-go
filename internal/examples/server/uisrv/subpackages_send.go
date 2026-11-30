package uisrv

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"net/http"

	"github.com/google/uuid"
	"github.com/open-telemetry/opamp-go/internal/examples/server/data"
	"github.com/open-telemetry/opamp-go/protobufs"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

func sendSubpackages(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid form", http.StatusBadRequest)
		return
	}
	uid, err := uuid.Parse(r.Form.Get("instanceid"))
	if err != nil {
		http.Error(w, "Invalid agent ID", http.StatusBadRequest)
		return
	}
	var offer protobufs.PackagesAvailable
	if err := protojson.Unmarshal([]byte(r.Form.Get("packages_available")), &offer); err != nil {
		http.Error(w, "Invalid PackagesAvailable JSON", http.StatusBadRequest)
		return
	}
	if err := validatePackagesAvailable(&offer); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	var config protobufs.AgentRemoteConfig
	if err := protojson.Unmarshal([]byte(r.Form.Get("remote_config_json")), &config); err != nil || config.Config == nil {
		http.Error(w, "Invalid AgentRemoteConfig JSON", http.StatusBadRequest)
		return
	}
	if err := validateSubpackageConfig(&offer, &config); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := data.AllAgents.SendPackageConfigToAgent(r.Context(), data.InstanceId(uid), &offer, &config); err != nil {
		http.Error(w, "Could not send ServerToAgent: "+err.Error(), http.StatusConflict)
		return
	}
	http.Redirect(w, r, "/agent?instanceid="+uid.String(), http.StatusSeeOther)
}

func validateSubpackageConfig(offer *protobufs.PackagesAvailable, config *protobufs.AgentRemoteConfig) error {
	if len(offer.Packages) != len(config.Config.ConfigMap) {
		return fmt.Errorf("package and configuration maps must contain the same TA names")
	}
	for name, pkg := range offer.Packages {
		entry, ok := config.Config.ConfigMap[name]
		if !ok || entry == nil || pkg == nil || pkg.Type != protobufs.PackageType_PackageType_Addon {
			return fmt.Errorf("package %q has no matching addon configuration", name)
		}
		if entry.Role != "addon-config" || entry.ContentType != "text/yaml" || (!bytes.Equal(entry.Body, []byte("[install]\nstate = enabled\n")) && !bytes.Equal(entry.Body, []byte("[install]\nstate = disabled\n"))) {
			return fmt.Errorf("invalid addon configuration for %q", name)
		}
	}
	encoded, err := (proto.MarshalOptions{Deterministic: true}).Marshal(config.Config)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(encoded)
	if !bytes.Equal(config.ConfigHash, sum[:]) {
		return fmt.Errorf("configuration hash does not match: generate the messages again")
	}
	return nil
}
