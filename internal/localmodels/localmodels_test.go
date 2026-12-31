// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package localmodels

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The test binary doubles as a model server: with FAKE_MODEL_PORT set it
// answers like llama-server (503 while "loading", then ready) and never
// returns, so the tests can start, watch and stop a real process.
func TestMain(m *testing.M) {
	if port := os.Getenv("FAKE_MODEL_PORT"); port != "" {
		fakeServer(port)
		return
	}
	os.Exit(m.Run())
}

func fakeServer(port string) {
	start := time.Now()
	load, _ := time.ParseDuration(os.Getenv("FAKE_MODEL_LOAD"))
	if os.Getenv("FAKE_MODEL_CRASH") != "" {
		fmt.Println("error: failed to load model")
		os.Exit(1)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) {
		if time.Since(start) < load {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})
	mux.HandleFunc("/v1/models", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"data":[{"id":"fake"}]}`))
	})
	fmt.Println("listening", port)
	_ = http.ListenAndServe("127.0.0.1:"+port, mux)
}

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	return ln.Addr().(*net.TCPAddr).Port
}

// fake is a profile that runs the test binary as its server.
func fake(t *testing.T, name string, port int, env ...string) Profile {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// env is passed through a tiny shell wrapper so each profile gets its own.
	script := filepath.Join(t.TempDir(), "serve.sh")
	body := "#!/bin/sh\nexport FAKE_MODEL_PORT=$1 " + strings.Join(env, " ") + "\nexec " + strconv.Quote(exe) + "\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return Profile{Name: name, Port: port, Command: []string{script, "{port}"}}
}

func TestLifecycle(t *testing.T) {
	s := Open(t.TempDir())
	ctx := context.Background()
	port := freePort(t)
	if err := s.Add(fake(t, "dory", port, "FAKE_MODEL_LOAD=1s")); err != nil {
		t.Fatal(err)
	}
	if st, _ := s.Status(ctx, "dory"); st.State != Stopped {
		t.Fatalf("new profile: %s", st.State)
	}
	st, err := s.Start(ctx, "dory", 20*time.Second)
	if err != nil || st.State != Ready || st.PID == 0 {
		t.Fatalf("start: %+v %v", st, err)
	}
	pid := st.PID
	again, _ := s.Start(ctx, "dory", time.Second)
	if again.PID != pid {
		t.Errorf("started a second copy: %d then %d", pid, again.PID)
	}
	list, _ := s.List(ctx)
	if len(list) != 1 || list[0].State != Ready || list[0].URL != fmt.Sprintf("http://127.0.0.1:%d/v1", port) {
		t.Errorf("list: %+v", list)
	}
	if out, _ := s.Tail("dory", 5); !strings.Contains(out, "listening") {
		t.Errorf("log: %q", out)
	}
	stopped, err := s.Stop(ctx, "dory")
	if err != nil || !stopped {
		t.Fatalf("stop: %v %v", stopped, err)
	}
	if alive(pid) {
		t.Fatal("process still running after stop")
	}
	if st, _ := s.Status(ctx, "dory"); st.State != Stopped {
		t.Errorf("after stop: %s", st.State)
	}
	if stopped, _ := s.Stop(ctx, "dory"); stopped {
		t.Error("stopped twice")
	}
}

func TestStartFailures(t *testing.T) {
	s := Open(t.TempDir())
	ctx := context.Background()
	if err := s.Add(fake(t, "broken", freePort(t), "FAKE_MODEL_CRASH=1")); err != nil {
		t.Fatal(err)
	}
	_, err := s.Start(ctx, "broken", 10*time.Second)
	if err == nil || !strings.Contains(err.Error(), "failed to load model") {
		t.Errorf("a server that dies should say why from its log: %v", err)
	}
	if st, _ := s.Status(ctx, "broken"); st.State != Exited {
		t.Errorf("state: %s", st.State)
	}

	if err := s.Add(fake(t, "slow", freePort(t), "FAKE_MODEL_LOAD=1m")); err != nil {
		t.Fatal(err)
	}
	st, err := s.Start(ctx, "slow", 1500*time.Millisecond)
	if err == nil || st.State != Starting {
		t.Errorf("slow load: %s %v", st.State, err)
	}
	_, _ = s.Stop(ctx, "slow")

	if _, err := s.Start(ctx, "nope", time.Second); err == nil {
		t.Error("started a profile that does not exist")
	}
}

// A server relay did not start is used as it is and never stopped.
func TestExternalServer(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	}))
	defer ts.Close()
	port, _ := strconv.Atoi(ts.URL[strings.LastIndex(ts.URL, ":")+1:])
	s := Open(t.TempDir())
	ctx := context.Background()
	if err := s.Add(fake(t, "mine", port)); err != nil {
		t.Fatal(err)
	}
	st, err := s.Start(ctx, "mine", time.Second)
	if err != nil || st.State != External || st.PID != 0 {
		t.Fatalf("external: %+v %v", st, err)
	}
	if stopped, _ := s.Stop(ctx, "mine"); stopped {
		t.Error("stopped a server relay did not start")
	}
}

func TestAddRules(t *testing.T) {
	s := Open(t.TempDir())
	dir := t.TempDir()
	model := filepath.Join(dir, "m.gguf")
	server := filepath.Join(dir, "llama-server")
	for _, f := range []string{model, server} {
		if err := os.WriteFile(f, []byte("x"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	ok := Profile{Name: "dory", Server: server, Model: model, Port: 8090}
	if err := s.Add(ok); err != nil {
		t.Fatal(err)
	}
	for name, p := range map[string]Profile{
		"bad name":      {Name: "Dory Big", Server: server, Model: model, Port: 8091},
		"bad port":      {Name: "x", Server: server, Model: model, Port: 70000},
		"missing model": {Name: "x", Server: server, Model: model + ".nope", Port: 8091},
		"no model":      {Name: "x", Server: server, Port: 8091},
		"port taken":    {Name: "other", Server: server, Model: model, Port: 8090},
	} {
		if err := s.Add(p); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	ok.Ctx, ok.Args = 65536, []string{"--reasoning", "on"}
	if err := s.Add(ok); err != nil {
		t.Errorf("replacing a profile: %v", err)
	}
	p, _ := s.Get("dory")
	got := strings.Join(p.CommandLine(), " ")
	want := server + " -m " + model + " --alias dory --host 127.0.0.1 --port 8090 --ctx-size 65536 --jinja --reasoning on"
	if got != want {
		t.Errorf("command:\n got %s\nwant %s", got, want)
	}
	if err := s.Remove(context.Background(), "dory"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get("dory"); err == nil {
		t.Error("removed profile still there")
	}
	if _, err := os.Stat(model); err != nil {
		t.Error("remove touched the model file")
	}
}

func TestScan(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	bin := filepath.Join(home, "llama-trial", "src", "build", "bin")
	_ = os.MkdirAll(bin, 0o755)
	_ = os.WriteFile(filepath.Join(bin, "llama-server"), []byte("#!/bin/sh\n"), 0o755)
	_ = os.WriteFile(filepath.Join(home, "llama-trial", "Dory.gguf"), []byte("1234"), 0o644)
	_ = os.MkdirAll(filepath.Join(home, "models", "node_modules"), 0o755)
	_ = os.WriteFile(filepath.Join(home, "models", "mmproj-vision.gguf"), []byte("x"), 0o644)
	_ = os.WriteFile(filepath.Join(home, "models", "node_modules", "skip.gguf"), []byte("x"), 0o644)
	extra := t.TempDir()
	_ = os.WriteFile(filepath.Join(extra, "Other.GGUF"), []byte("x"), 0o644)

	ollama := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/tags" {
			_ = json.NewEncoder(w).Encode(map[string]any{"models": []map[string]string{{"name": "qwen3:8b"}}})
			return
		}
		http.NotFound(w, r)
	}))
	defer ollama.Close()
	openai := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" {
			_, _ = w.Write([]byte(`{"data":[{"id":"dory"}]}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer openai.Close()
	old := Ports
	Ports = []int{portOf(ollama.URL), portOf(openai.URL), freePort(t)}
	defer func() { Ports = old }()

	f := Open(t.TempDir()).Scan(context.Background(), []string{extra})
	if len(f.Servers) != 2 {
		t.Fatalf("servers: %+v", f.Servers)
	}
	kinds := f.Servers[0].Kind + "," + f.Servers[1].Kind
	if !strings.Contains(kinds, "ollama") || !strings.Contains(kinds, "openai") {
		t.Errorf("kinds: %s", kinds)
	}
	var names []string
	for _, m := range f.Files {
		names = append(names, m.Name)
	}
	if strings.Join(names, ",") != "Dory.gguf,Other.GGUF" && strings.Join(names, ",") != "Other.GGUF,Dory.gguf" {
		t.Errorf("files: %v (projectors and node_modules are skipped)", names)
	}
	if len(f.Binaries) != 1 || !strings.HasSuffix(f.Binaries[0], "bin/llama-server") {
		t.Errorf("binaries: %v", f.Binaries)
	}
}

func portOf(u string) int {
	p, _ := strconv.Atoi(u[strings.LastIndex(u, ":")+1:])
	return p
}

// A process id relay remembers but that now belongs to something else is
// never signalled.
func TestStopLeavesAReusedPIDAlone(t *testing.T) {
	other := exec.Command("sleep", "30")
	if err := other.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.Process.Kill(); _ = other.Wait() }()
	s := Open(t.TempDir())
	if err := s.Add(fake(t, "dory", freePort(t))); err != nil {
		t.Fatal(err)
	}
	f, _ := s.load()
	f.Running["dory"] = Running{PID: other.Process.Pid, Started: time.Now().Add(-time.Hour), Command: []string{"/opt/llama/llama-server"}}
	if err := s.save(f); err != nil {
		t.Fatal(err)
	}
	if stopped, err := s.Stop(context.Background(), "dory"); stopped || err != nil {
		t.Fatalf("stopped someone else's process: %v %v", stopped, err)
	}
	if !alive(other.Process.Pid) {
		t.Fatal("the unrelated process was killed")
	}
}

func TestMaxTokens(t *testing.T) {
	for ctx, want := range map[int]int{0: 8192, 32768: 8192, 65536: 16384, 262144: 32768} {
		if got := MaxTokens(ctx); got != want {
			t.Errorf("MaxTokens(%d) = %d, want %d", ctx, got, want)
		}
	}
}
