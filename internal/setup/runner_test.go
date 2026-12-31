package setup

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestAPIRunnerDetectCarriesCloudAndComplete pins status parity over the HTTP
// transport: the API runner keeps the server's cloud join and complete flag
// instead of dropping them when it builds a State.
func TestAPIRunnerDetectCarriesCloudAndComplete(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/v1/setup/status" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(StatusResponse{
			Version:    1,
			InstanceID: "inst-api",
			Role:       RoleClient,
			Exposure:   ExposureLoopback,
			Cloud:      CloudOptions{Join: true, URL: HostedURL},
			Complete:   true,
		})
	}))
	defer srv.Close()

	st, err := NewAPIRunner(srv.URL, "key").Detect(context.Background())
	if err != nil {
		t.Fatalf("apiRunner.Detect: %v", err)
	}
	if !st.Complete {
		t.Fatal("apiRunner.Detect dropped status.complete")
	}
	if !st.Cloud.Join || st.Cloud.URL != HostedURL {
		t.Fatalf("apiRunner.Detect cloud = %+v, want join=true url=%q", st.Cloud, HostedURL)
	}
}
