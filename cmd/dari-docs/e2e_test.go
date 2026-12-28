package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mupt-ai/dari-docs/internal/config"
	"github.com/mupt-ai/dari-docs/internal/selfbench"
)

// Exercise the compiled binary, real git merge base, and current wire formats.
// Only the local fixture sees the synthetic key; no models or sandboxes run.
func TestDocumentationReviewCLI(t *testing.T) {
	const root = "/api/orgs/acme/repos"
	const dataset = "evals/docs-123abc"
	const target = root + "/" + dataset
	var mu sync.Mutex
	var envs []selfbench.Environment
	var deleted []string
	created := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer fixture" {
			t.Error("missing fixture auth")
			w.WriteHeader(401)
			return
		}
		switch r.Method + " " + r.URL.Path {
		case "GET " + root:
			extra := ""
			if created {
				extra = `,{"kind":"eval","fullName":"evals/docs-123abc"}`
			}
			fmt.Fprintf(w, `{"repos":[{"kind":"github","fullName":"Acme/SDK","docsCheck":true,"docsDataset":"evals/docs-123abc"}%s]}`, extra)
		case "GET " + root + "/acme/sdk":
			fmt.Fprint(w, `{"repo":{"fullName":"Acme/SDK"}}`)
		case "GET " + root + "/acme/sdk/evaluations/catalog":
			fmt.Fprint(w, `{"models":[{"id":"fixture-model","harnesses":["pi"]}],"managed":{"models":true,"sandbox":true}}`)
		case "GET " + root + "/acme/sdk/generation-options", "GET " + target + "/generation-options":
			fmt.Fprint(w, `{"available":true,"managed":{"models":true,"sandbox":true}}`)
		case "POST /api/orgs/acme/evals":
			var body struct{ Name string }
			if json.NewDecoder(r.Body).Decode(&body) != nil || body.Name != "docs-123abc" || created {
				t.Error("unexpected eval creation")
			}
			created = true
			w.WriteHeader(201)
		case "POST " + target + "/tasks/from-scenario":
			var body struct{ Generation map[string]string }
			if json.NewDecoder(r.Body).Decode(&body) != nil || body.Generation["modelAccess"] != "managed" {
				t.Error("missing authoring settings")
			}
			fmt.Fprint(w, `{"task":{"runId":"r","taskId":"client"}}`)
		case "GET " + target + "/tasks":
			fmt.Fprint(w, `{"tasks":[{"runId":"r","taskId":"client","state":"accepted"}]}`)
		case "GET " + target + "/environments":
			json.NewEncoder(w).Encode(map[string]any{"environments": envs})
		case "POST " + target + "/environments/docs":
			var body struct {
				Name          string
				Archive       []byte
				ArchiveSha256 string
				Generation    struct {
					VerificationOnly             bool
					Sandbox, SandboxCredentialId string
				}
			}
			dec := json.NewDecoder(r.Body)
			dec.DisallowUnknownFields()
			if err := dec.Decode(&body); err != nil || !body.Generation.VerificationOnly || body.Generation.SandboxCredentialId != "managed-sandbox" || body.ArchiveSha256 != fmt.Sprintf("%x", sha256.Sum256(body.Archive)) {
				t.Errorf("invalid docs environment: %v", err)
				w.WriteHeader(400)
				return
			}
			want := "old"
			if len(envs) > 0 {
				want = "new"
			}
			checkArchive(t, body.Archive, want)
			env := selfbench.Environment{ID: int64(len(envs) + 1), Name: body.Name, DocsArchiveSHA256: body.ArchiveSha256}
			envs = append(envs, env)
			w.WriteHeader(201)
			json.NewEncoder(w).Encode(map[string]any{"environment": env})
		case "GET " + target + "/environments/1", "GET " + target + "/environments/2":
			fmt.Fprintf(w, `{"environment":{"id":%s,"tasks":{"ready":1,"checking":0,"total":1}},"tasks":[{"task":{"runId":"r","taskId":"client"},"runId":"variant","state":"accepted"}]}`, filepath.Base(r.URL.Path))
		case "POST " + target + "/evaluations/batches":
			var b selfbench.BatchRequest
			if err := json.NewDecoder(r.Body).Decode(&b); err != nil || b.Baseline == nil || *b.Baseline || len(b.Conditions) != 2 || b.Conditions[0].Environment != 1 || b.Conditions[1].Environment != 2 || len(b.Tasks) != 1 || b.Tasks[0].String() != "r/client" {
				t.Errorf("wrong batch: %+v", b)
			}
			fmt.Fprintf(w, `{"id":%q,"runs":[{"id":"before","status":"completed","trials":1},{"id":"after","status":"completed","trials":1}]}`, b.ID)
		case "GET " + target + "/evaluations/before", "GET " + target + "/evaluations/after":
			id, reward := 1, 0
			if strings.HasSuffix(r.URL.Path, "after") {
				id, reward = 2, 1
			}
			fmt.Fprintf(w, `{"modelName":"fixture-model","status":"completed","condition":{"environment":{"id":%d}},"trials":[{"runId":"r","taskId":"client","harness":"pi","status":"completed","modelVerified":true,"apiCostUsd":0,"rewards":{"reward":%d}}]}`, id, reward)
		case "DELETE " + target + "/environments/1", "DELETE " + target + "/environments/2":
			deleted = append(deleted, r.URL.Path)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	dir := t.TempDir()
	bin := filepath.Join(dir, "dari-docs")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v %s", err, out)
	}
	run := func(name string, args ...string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, name, args...)
		cmd.Dir = dir
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "SELFBENCH_API_URL=" + server.URL, "SELFBENCH_ORG=acme", "SELFBENCH_API_KEY=fixture"}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	run("git", "init", "-q")
	if err := os.Mkdir(filepath.Join(dir, "docs"), 0755); err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"old", "new"} {
		for path, content := range map[string]string{"docs/start.md": text, "README.md": "shared", "code.go": text} {
			if err := os.WriteFile(filepath.Join(dir, path), []byte(content), 0644); err != nil {
				t.Fatal(err)
			}
		}
		run("git", "add", "docs", "README.md", "code.go")
		run("git", "-c", "user.name=Fixture", "-c", "user.email=test@example.org", "commit", "-qm", text)
	}
	run(bin, "init", "--repo", "acme/sdk")
	run(bin, "tasks", "add", "Build a client")
	cfg, err := config.Read(config.Path(dir))
	if err != nil || cfg.Benchmark != "" || len(cfg.Tasks) != 1 || cfg.Models[0].CatalogID != "fixture-model" {
		t.Fatalf("unexpected config: %+v %v", cfg, err)
	}
	if out := run(bin, "tasks", "list"); !strings.Contains(out, "r/client") {
		t.Fatal(out)
	}
	for _, explicit := range []bool{false, true} {
		if explicit {
			// The config written by SelfBench src/api/docs-workflow.ts.
			workflow := fmt.Sprintf(`{"apiUrl":%q,"org":"acme","repo":"acme/sdk","benchmark":"docs-123abc","docs":["docs","README.md"],"tasks":["r/client"],"generation":{"verificationOnly":true,"sandbox":"managed","sandboxCredentialId":"managed-sandbox"},"models":[{"catalogId":"fixture-model","credentialId":"managed-model","harnesses":["pi"]}],"sandbox":"managed","sandboxCredentialId":"managed-sandbox"}`, server.URL)
			if err := os.WriteFile(config.Path(dir), []byte(workflow), 0644); err != nil {
				t.Fatal(err)
			}
		}

		out := run(bin, "check", "--base", "HEAD~1", "--pr", "12", "--poll", "1ms")
		for _, part := range []string{"1 of 1 before/after pairs", "now passes", "fixture-model", "/docs-checks/acme/sdk/results"} {
			if !strings.Contains(out, part) {
				t.Fatalf("missing %q: %s", part, out)
			}
		}
	}
	run(bin, "cleanup", "--pr", "12")
	mu.Lock()
	defer mu.Unlock()
	if len(envs) != 2 || len(deleted) != 2 {
		t.Fatalf("built %d, deleted %d", len(envs), len(deleted))
	}
	for i, side := range []string{"before", "after"} {
		pattern := `^dari-docs [0-9a-f]{10} #12 ` + side + ` [0-9a-f]{10}$`
		if !regexp.MustCompile(pattern).MatchString(envs[i].Name) {
			t.Errorf("wrong snapshot name: %q", envs[i].Name)
		}
		t.Log(envs[i].Name)
	}
}

func checkArchive(t *testing.T, data []byte, want string) {
	t.Helper()
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Error(err)
		return
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	files := map[string]string{}
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil || h.Typeflag != tar.TypeReg {
			t.Errorf("invalid docs entry: %v %v", h, err)
			return
		}
		b, err := io.ReadAll(tr)
		if err != nil {
			t.Error(err)
		}
		files[h.Name] = string(b)
	}
	if len(files) != 2 || files["README.md"] != "shared" || files["docs/start.md"] != want {
		t.Errorf("wrong snapshot: %v", files)
	}
}
