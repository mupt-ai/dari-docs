package selfbench

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCancelBatchStopsTheStoredBatch(t *testing.T) {
	const id = "771c3300-fd9e-5655-8022-40e9d69a4f66"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/orgs/acme/repos/acme/docs/evaluations/batches/"+id+"/cancel" {
			t.Errorf("unexpected cancellation request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	client := &Client{BaseURL: server.URL, Org: "acme"}
	if err := client.CancelBatch(t.Context(), "acme/docs", id); err != nil {
		t.Fatal(err)
	}
}

func TestDiscoveryNeverGuessesTheTarget(t *testing.T) {
	for _, tc := range []struct {
		name, reply string
		status      int
		wantErr     bool
	}{
		{"legacy repo", `{"repos":[{"fullName":"acme/sdk"},{"fullName":"other/sdk","docsDataset":"evals/docs-other"}]}`, 200, false},
		{"invalid connection", `{"repos":[{"fullName":"acme/sdk","docsCheck":true}]}`, 200, true},
		{"invalid response", `{}`, 200, true},
		{"forbidden", `{"error":"forbidden"}`, 403, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(tc.status); w.Write([]byte(tc.reply)) }))
			defer server.Close()
			client := Client{BaseURL: server.URL, Org: "acme"}
			name, _, err := client.DocsDataset(t.Context(), "acme/sdk")
			if name != "" || (err != nil) != tc.wantErr {
				t.Fatalf("got %q, %v", name, err)
			}
		})
	}
}

func TestEnvironmentStartFailuresAreNotPolled(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(201)
		w.Write([]byte(`{"environment":{"id":1},"failures":["client: no draft"]}`))
	}))
	defer server.Close()
	client := Client{BaseURL: server.URL, Org: "acme"}
	_, err := client.CreateEnvironment(t.Context(), "acme/sdk", "before", EnvironmentSpec{Script: "true"}, nil)
	if err == nil || err.Error() != "builds did not start: client: no draft" {
		t.Fatal(err)
	}
}
