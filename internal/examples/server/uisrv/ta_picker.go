package uisrv

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"regexp"
	"strings"
)

var taRootName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*$`)

type taArchiveOption struct {
	File        string `json:"file"`
	Name        string `json:"name"`
	Version     string `json:"version"`
	DownloadURL string `json:"downloadUrl"`
	Error       string `json:"error,omitempty"`
}

func availableTAArchives(dir, baseURL string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		base, err := url.Parse(baseURL)
		if dir == "" || err != nil || !validPackageDownloadURL(base) || base.RawQuery != "" {
			http.Error(w, "Package picker is not configured", http.StatusServiceUnavailable)
			return
		}
		root, err := os.OpenRoot(dir)
		if err != nil {
			http.Error(w, "Cannot open package directory", http.StatusInternalServerError)
			return
		}
		defer root.Close()
		entries, err := os.ReadDir(dir)
		if err != nil {
			http.Error(w, "Cannot read package directory", http.StatusInternalServerError)
			return
		}
		options := make([]taArchiveOption, 0)
		for _, e := range entries {
			name := e.Name()
			lower := strings.ToLower(name)
			if !e.Type().IsRegular() || !(strings.HasSuffix(lower, ".tgz") || strings.HasSuffix(lower, ".tar.gz") || strings.HasSuffix(lower, ".spl")) {
				continue
			}
			option := taArchiveOption{File: name}
			f, err := root.Open(name)
			if err == nil {
				info, statErr := f.Stat()
				if statErr != nil || !info.Mode().IsRegular() {
					err = fmt.Errorf("not a regular file")
				} else {
					option.Name, option.Version, err = taArchiveMetadata(f)
				}
				_ = f.Close()
			}
			if err != nil {
				option.Error = err.Error()
			} else {
				u := *base
				u.Path = strings.TrimSuffix(base.Path, "/") + "/" + name
				u.RawPath = ""
				option.DownloadURL = u.String()
				option.Name = "splunk_ta:" + option.Name
			}
			options = append(options, option)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(options)
	}
}

// taArchiveMetadata reads metadata without extracting or executing archive files.
// It verifies a single root and regular entries, and limits decompressed data.
func taArchiveMetadata(input io.Reader) (string, string, error) {
	gz, err := gzip.NewReader(input)
	if err != nil {
		return "", "", fmt.Errorf("not a gzip archive")
	}
	defer gz.Close()
	limited := &io.LimitedReader{R: gz, N: 1<<30 + 1}
	tr := tar.NewReader(limited)
	var root string
	var appConf []byte
	count := 0
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", "", fmt.Errorf("invalid tar archive")
		}
		count++
		if count > 10000 {
			return "", "", fmt.Errorf("too many archive entries")
		}
		name := h.Name
		for strings.HasPrefix(name, "./") {
			name = strings.TrimPrefix(name, "./")
		}
		name = strings.TrimSuffix(name, "/")
		if name == "" || strings.Contains(name, "\\") || strings.HasPrefix(name, "/") || path.Clean(name) != name {
			return "", "", fmt.Errorf("unsafe archive path")
		}
		parts := strings.Split(name, "/")
		if !taRootName.MatchString(parts[0]) || strings.HasSuffix(parts[0], ".") {
			return "", "", fmt.Errorf("invalid TA directory name")
		}
		if root == "" {
			root = parts[0]
		} else if root != parts[0] {
			return "", "", fmt.Errorf("archive has multiple app directories")
		}
		if h.Typeflag != tar.TypeDir && h.Typeflag != tar.TypeReg && h.Typeflag != tar.TypeRegA {
			return "", "", fmt.Errorf("archive contains unsupported links or file types")
		}
		if len(parts) == 3 && parts[1] == "default" && parts[2] == "app.conf" && h.Typeflag != tar.TypeDir {
			if appConf != nil || h.Size > 1<<20 {
				return "", "", fmt.Errorf("invalid app.conf")
			}
			appConf, err = io.ReadAll(io.LimitReader(tr, 1<<20+1))
			if err != nil {
				return "", "", fmt.Errorf("cannot read app.conf")
			}
		}
	}
	if _, err := io.Copy(io.Discard, limited); err != nil {
		return "", "", fmt.Errorf("invalid gzip archive")
	}
	if limited.N <= 0 {
		return "", "", fmt.Errorf("archive too large")
	}
	if root == "" {
		return "", "", fmt.Errorf("archive is empty")
	}
	return root, appVersion(appConf), nil
}
func appVersion(content []byte) string {
	section := ""
	versions := map[string]string{}
	s := bufio.NewScanner(strings.NewReader(string(content)))
	for s.Scan() {
		line := strings.TrimSpace(s.Text())
		if strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") || line == "" {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section = strings.TrimSpace(line[1 : len(line)-1])
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if ok && strings.TrimSpace(k) == "version" && (section == "launcher" || section == "id") {
			versions[section] = strings.TrimSpace(v)
		}
	}
	if versions["launcher"] != "" {
		return versions["launcher"]
	}
	return versions["id"]
}
