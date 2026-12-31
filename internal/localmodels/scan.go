// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package localmodels

import (
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Server is a model server found answering on this machine.
type Server struct {
	Kind   string   `json:"kind"` // ollama, or openai for any /v1 server (llama.cpp, LM Studio, vLLM)
	URL    string   `json:"url"`  // what an agent's base_url should be
	Models []string `json:"models"`
}

// File is a model file found on disk.
type File struct {
	Path string `json:"path"`
	Name string `json:"name"`
	Size int64  `json:"size"`
}

// Found is everything Scan saw.
type Found struct {
	Servers  []Server `json:"servers"`
	Files    []File   `json:"files"`
	Binaries []string `json:"binaries"` // llama-server builds
}

// Ports are where local model servers usually listen: llama.cpp 8080,
// vLLM 8000, LM Studio 1234, Ollama 11434, and a few common neighbours.
var Ports = []int{8080, 8081, 8000, 8001, 1234, 11434, 5000}

// Scan finds model servers on this machine's usual ports (and the ports of
// saved profiles), model files (.gguf) in the usual folders and dirs, and
// llama-server builds. It never walks the whole home folder: on a Mac that
// takes minutes.
func (s *Store) Scan(ctx context.Context, dirs []string) Found {
	ports := append([]int(nil), Ports...)
	if f, err := s.load(); err == nil {
		for _, p := range f.Profiles {
			ports = append(ports, p.Port)
		}
	}
	var out Found
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); out.Servers = s.servers(ctx, unique(ports)) }()
	go func() { defer wg.Done(); out.Files, out.Binaries = files(append(modelDirs(), dirs...)) }()
	wg.Wait()
	return out
}

func unique(ports []int) []int {
	seen := map[int]bool{}
	var out []int
	for _, p := range ports {
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	sort.Ints(out)
	return out
}

func (s *Store) servers(ctx context.Context, ports []int) []Server {
	found := make([]*Server, len(ports))
	var wg sync.WaitGroup
	for i, port := range ports {
		wg.Add(1)
		go func() {
			defer wg.Done()
			found[i] = s.probe(ctx, "http://127.0.0.1:"+strconv.Itoa(port))
		}()
	}
	wg.Wait()
	var out []Server
	for _, f := range found {
		if f != nil {
			out = append(out, *f)
		}
	}
	return out
}

// probe asks one address what it serves: Ollama's /api/tags first, then
// the OpenAI-compatible /v1/models.
func (s *Store) probe(ctx context.Context, base string) *Server {
	var tags struct {
		Models []struct {
			Name string `json:"name"`
		} `json:"models"`
	}
	if s.getJSON(ctx, base+"/api/tags", &tags) && len(tags.Models) > 0 {
		srv := &Server{Kind: "ollama", URL: base + "/v1"}
		for _, m := range tags.Models {
			srv.Models = append(srv.Models, m.Name)
		}
		return srv
	}
	var list struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if s.getJSON(ctx, base+"/v1/models", &list) {
		srv := &Server{Kind: "openai", URL: base + "/v1"}
		for _, m := range list.Data {
			srv.Models = append(srv.Models, m.ID)
		}
		return srv
	}
	return nil
}

func (s *Store) getJSON(ctx context.Context, url string, v any) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return false
	}
	res, err := s.Client.Do(req)
	if err != nil {
		return false
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return false
	}
	return json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(v) == nil
}

// modelDirs are where model files usually are: llama.cpp's and Hugging
// Face's caches, LM Studio's folder, ~/models, and llama.cpp checkouts in
// the home folder.
func modelDirs() []string {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	dirs := []string{
		filepath.Join(home, "models"), filepath.Join(home, "Models"),
		filepath.Join(home, ".cache", "llama.cpp"), filepath.Join(home, "Library", "Caches", "llama.cpp"),
		filepath.Join(home, ".cache", "huggingface", "hub"),
		filepath.Join(home, ".lmstudio", "models"), filepath.Join(home, ".cache", "lm-studio", "models"),
	}
	// llama.cpp checkouts and trial folders directly in the home folder,
	// such as ~/llama.cpp or ~/llama-dory-trial.x
	if entries, err := os.ReadDir(home); err == nil {
		for _, e := range entries {
			if e.IsDir() && strings.HasPrefix(strings.ToLower(e.Name()), "llama") {
				dirs = append(dirs, filepath.Join(home, e.Name()))
			}
		}
	}
	return dirs
}

// skipDirs are never worth walking for models.
var skipDirs = map[string]bool{".git": true, "node_modules": true, "CMakeFiles": true, "__pycache__": true, ".venv": true}

const maxDepth = 6

// files walks dirs (to maxDepth) for .gguf files and llama-server binaries.
func files(dirs []string) ([]File, []string) {
	var fs []File
	var bins []string
	seen := map[string]bool{}
	for _, root := range dirs {
		root = filepath.Clean(root)
		if seen[root] {
			continue
		}
		seen[root] = true
		walkModels(root, &fs, &bins, seen)
	}
	if p, err := exec.LookPath("llama-server"); err == nil && !seen[p] {
		bins = append(bins, p)
	}
	sort.Slice(fs, func(i, j int) bool { return fs[i].Path < fs[j].Path })
	sort.Strings(bins)
	return fs, bins
}

func walkModels(root string, out *[]File, bins *[]string, seen map[string]bool) {
	depth0 := strings.Count(root, string(filepath.Separator))
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if p != root && (skipDirs[d.Name()] || strings.Count(p, string(filepath.Separator))-depth0 >= maxDepth) {
				return filepath.SkipDir
			}
			return nil
		}
		if seen[p] {
			return nil
		}
		switch {
		case strings.EqualFold(filepath.Ext(d.Name()), ".gguf") && !strings.Contains(strings.ToLower(d.Name()), "mmproj"):
			seen[p] = true
			info, err := os.Stat(p) // follows the Hugging Face cache's symlinks
			if err == nil && info.Mode().IsRegular() {
				*out = append(*out, File{Path: p, Name: d.Name(), Size: info.Size()})
			}
		case d.Name() == "llama-server" && d.Type().IsRegular():
			seen[p] = true
			if info, err := d.Info(); err == nil && info.Mode()&0o111 != 0 {
				*bins = append(*bins, p)
			}
		}
		return nil
	})
}
