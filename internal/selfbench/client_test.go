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
