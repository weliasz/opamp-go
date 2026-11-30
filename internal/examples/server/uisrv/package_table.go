package uisrv

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/open-telemetry/opamp-go/protobufs"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

const maxPackageDownloadBytes = 128 << 20

var packageDownloadClient = &http.Client{
	Timeout: 45 * time.Second,
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return fmt.Errorf("too many package download redirects")
		}
		if !validPackageDownloadURL(req.URL) {
			return fmt.Errorf("invalid package download redirect")
		}
		req.Header.Del("Referer")
		return nil
	},
}

type packageRow struct {
	Name        string `json:"name"`
	Version     string `json:"version"`
	DownloadURL string `json:"downloadUrl"`
	Enabled     bool   `json:"enabled"`
}

func preparePackageOffer(client *http.Client) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if mediaType != "application/json" {
			http.Error(w, "Expected application/json", http.StatusUnsupportedMediaType)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
		decoder := json.NewDecoder(r.Body)
		var rows []packageRow
		if err := decoder.Decode(&rows); err != nil || rows == nil || len(rows) > 32 || decoder.Decode(new(json.RawMessage)) != io.EOF {
			http.Error(w, "Expected an array of up to 32 package rows", http.StatusBadRequest)
			return
		}

		ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
		defer cancel()
		offer, err := packageOfferFromRows(ctx, client, rows)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		body, err := (protojson.MarshalOptions{Indent: "  ", EmitDefaultValues: true}).Marshal(offer)
		if err != nil {
			http.Error(w, "Could not encode the offer", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	}
}

// prepareSubpackages generates both complete assignment snapshots from one
// validated set of rows. It never sends either message.
func prepareSubpackages(client *http.Client) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if mediaType != "application/json" {
			http.Error(w, "Expected application/json", http.StatusUnsupportedMediaType)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
		var rows []packageRow
		decoder := json.NewDecoder(r.Body)
		if err := decoder.Decode(&rows); err != nil || rows == nil || len(rows) > 32 || decoder.Decode(new(json.RawMessage)) != io.EOF {
			http.Error(w, "Expected an array of up to 32 package rows", http.StatusBadRequest)
			return
		}
		for i, row := range rows {
			if !strings.HasPrefix(strings.TrimSpace(row.Name), "splunk_ta:") || strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(row.Name), "splunk_ta:")) == "" {
				http.Error(w, fmt.Sprintf("row %d needs a TA name such as splunk_ta:Splunk_TA_nix", i+1), http.StatusBadRequest)
				return
			}
		}
		ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
		defer cancel()
		offer, err := packageOfferFromRows(ctx, client, rows)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		configs := &protobufs.AgentConfigMap{ConfigMap: make(map[string]*protobufs.AgentConfigObject, len(rows))}
		for _, row := range rows {
			state := "disabled"
			if row.Enabled {
				state = "enabled"
			}
			configs.ConfigMap[strings.TrimSpace(row.Name)] = &protobufs.AgentConfigObject{Body: []byte("[install]\nstate = " + state + "\n"), Role: "addon-config", ContentType: "text/yaml"}
		}
		encoded, err := (proto.MarshalOptions{Deterministic: true}).Marshal(configs)
		if err != nil {
			http.Error(w, "Cannot encode configuration", http.StatusInternalServerError)
			return
		}
		hash := sha256.Sum256(encoded)
		marshaler := protojson.MarshalOptions{Indent: "  ", EmitDefaultValues: true}
		offerJSON, err := marshaler.Marshal(offer)
		if err != nil {
			http.Error(w, "Cannot encode package offer", http.StatusInternalServerError)
			return
		}
		configJSON, err := marshaler.Marshal(&protobufs.AgentRemoteConfig{Config: configs, ConfigHash: hash[:]})
		if err != nil {
			http.Error(w, "Cannot encode configuration", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]json.RawMessage{"packagesAvailable": offerJSON, "agentRemoteConfig": configJSON})
	}
}

func packageOfferFromRows(ctx context.Context, client *http.Client, rows []packageRow) (*protobufs.PackagesAvailable, error) {
	offer := &protobufs.PackagesAvailable{Packages: make(map[string]*protobufs.PackageAvailable, len(rows))}
	for i, row := range rows {
		name := strings.TrimSpace(row.Name)
		version := strings.TrimSpace(row.Version)
		if version == "" {
			return nil, fmt.Errorf("row %d needs a version", i+1)
		}
		if _, exists := offer.Packages[name]; exists {
			return nil, fmt.Errorf("row %d repeats package name %q", i+1, name)
		}
		typ := protobufs.PackageType_PackageType_TopLevel
		if name != "" {
			prefix, suffix, ok := strings.Cut(name, ":")
			if !ok || prefix == "" || suffix == "" {
				return nil, fmt.Errorf("row %d needs an addon name like file:smoke", i+1)
			}
			typ = protobufs.PackageType_PackageType_Addon
		}

		downloadURL := strings.TrimSpace(row.DownloadURL)
		u, err := url.Parse(downloadURL)
		if err != nil || !validPackageDownloadURL(u) {
			return nil, fmt.Errorf("row %d needs an absolute HTTP or HTTPS URL without credentials or a fragment", i+1)
		}
		contentHash, err := packageContentHash(ctx, client, u)
		if err != nil {
			return nil, fmt.Errorf("row %d: %w", i+1, err)
		}
		pkg := &protobufs.PackageAvailable{
			Type: typ, Version: version,
			File: &protobufs.DownloadableFile{DownloadUrl: downloadURL, ContentHash: contentHash},
		}
		pkg.Hash, err = packageMessageHash(pkg)
		if err != nil {
			return nil, err
		}
		offer.Packages[name] = pkg
	}
	var err error
	offer.AllPackagesHash, err = packageMessageHash(offer)
	return offer, err
}

func validPackageDownloadURL(u *url.URL) bool {
	return u.Hostname() != "" && u.User == nil && u.Fragment == "" &&
		(u.Scheme == "http" || u.Scheme == "https")
}

func hashPackageDownload(ctx context.Context, client *http.Client, downloadURL string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, downloadURL, nil)
	if err != nil {
		return nil, fmt.Errorf("invalid download URL")
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("could not fetch package from the artifact server")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("artifact server returned HTTP %d", resp.StatusCode)
	}
	hash := sha256.New()
	n, err := io.Copy(hash, io.LimitReader(resp.Body, maxPackageDownloadBytes+1))
	if err != nil {
		return nil, fmt.Errorf("could not read package from the artifact server")
	}
	if n > maxPackageDownloadBytes {
		return nil, fmt.Errorf("package exceeds 128 MiB")
	}
	return hash.Sum(nil), nil
}
