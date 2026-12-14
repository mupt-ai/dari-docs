package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/mupt-ai/dari-docs/internal/config"
)

// Author a greenfield task through the real command; the GitHub repository must
// not receive the scenario or a commit field the custom benchmark API rejects.
func TestTasksAddTargetsCustomBenchmark(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/orgs/acme/repos/evals/sdk-quickstart/tasks/from-scenario" {
			t.Errorf("unexpected API request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var input map[string]any
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			t.Errorf("invalid scenario: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if _, hasCommit := input["commit"]; hasCommit || input["greenfield"] != true || input["scenario"] != "Build an SDK client" {
			t.Errorf("wrong scenario payload: %v", input)
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"task":{"runId":"scenario-run","taskId":"client"}}`))
	}))
	defer server.Close()
	t.Setenv("SELFBENCH_API_URL", server.URL)
	t.Setenv("SELFBENCH_API_KEY", "test-key")
	t.Setenv("SELFBENCH_ORG", "acme")
	path := config.Path(t.TempDir())
	cfg := config.Template("acme", "acme/sdk", "sonnet")
	cfg.Benchmark = "sdk-quickstart"
	if err := config.Save(path, cfg); err != nil {
		t.Fatal(err)
	}
	cmd := newRoot()
	cmd.SetArgs([]string{"tasks", "add", "--config", path, "--greenfield", "Build an SDK client"})
	if err := cmd.ExecuteContext(t.Context()); err != nil {
		t.Fatal(err)
	}
	result, err := config.Read(path)
	if err != nil || len(result.Tasks) != 1 || result.Tasks[0] != "scenario-run/client" {
		t.Fatalf("task ref not saved: %v (%v)", result.Tasks, err)
	}
}

// A self-bench login's key only goes to the deployment it was made for.
func TestConnectionUsesTheLoginOnlyForItsOwnDeployment(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("SELFBENCH_API_KEY", "")
	t.Setenv("SELFBENCH_ORG", "")
	t.Setenv("SELFBENCH_API_URL", "")
	if err := os.MkdirAll(filepath.Join(dir, "self-bench"), 0o700); err != nil {
		t.Fatal(err)
	}
	login := `{"apiUrl":"https://app.selfbench.dev","apiKey":"sb-login","org":"acme"}`
	if err := os.WriteFile(filepath.Join(dir, "self-bench", "config.json"), []byte(login), 0o600); err != nil {
		t.Fatal(err)
	}

	c, err := connection(config.Config{})
	if err != nil || c.APIKey != "sb-login" || c.Org != "acme" || c.BaseURL != "https://app.selfbench.dev" {
		t.Fatalf("hosted: %+v, %v; want the login's key and workspace", c, err)
	}
	if c, err := connection(config.Config{APIURL: "https://selfbench.internal.example"}); err == nil {
		t.Fatalf("self-hosted config got the hosted login's key: %+v", c)
	}
	t.Setenv("SELFBENCH_API_KEY", "sb-env")
	t.Setenv("SELFBENCH_ORG", "other")
	if c, _ := connection(config.Config{Org: "configured"}); c.APIKey != "sb-env" || c.Org != "other" {
		t.Errorf("environment: %+v; SELFBENCH_API_KEY and SELFBENCH_ORG come first", c)
	}
}
