package setup

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestNormalizeOptionsProviderSourcePairing(t *testing.T) {
	cases := []struct {
		name    string
		opts    Options
		wantErr string
	}{
		{
			name: "local source derives provider",
			opts: Options{ModelSource: ModelSourceLocalLlama, ModelID: "lfm-8b-gguf"},
		},
		{
			name: "local source matching provider",
			opts: Options{ModelSource: ModelSourceLocalLlama, ModelID: "lfm-8b-gguf", ProviderID: "local-gguf"},
		},
		{
			name:    "local source mismatched provider rejected",
			opts:    Options{ModelSource: ModelSourceLocalLlama, ModelID: "lfm-8b-gguf", ProviderID: "openai"},
			wantErr: `provider_id "openai" does not match model_source "local-llama"`,
		},
		{
			name:    "manual source mismatched provider rejected",
			opts:    Options{ModelSource: ModelSourceManual, ModelID: "example-model", BaseURL: "http://127.0.0.1:8080/v1", ProviderID: "openai"},
			wantErr: `provider_id "openai" does not match model_source "manual"`,
		},
		{
			name:    "manual source requires base_url",
			opts:    Options{ModelSource: ModelSourceManual, ModelID: "example-model"},
			wantErr: "base_url is required",
		},
		{
			name:    "manual source rejects non-http scheme",
			opts:    Options{ModelSource: ModelSourceManual, ModelID: "example-model", BaseURL: "ftp://example.invalid/v1"},
			wantErr: "must use http or https scheme",
		},
		{
			name:    "cloud source requires provider",
			opts:    Options{ModelSource: ModelSourceCloud, ModelID: "gpt-image-1"},
			wantErr: "provider_id is required for cloud model source",
		},
		{
			name: "cloud source catalog provider",
			opts: Options{ModelSource: ModelSourceCloud, ModelID: "gpt-image-1", ProviderID: "openai"},
		},
		{
			name: "cloud source custom provider",
			opts: Options{ModelSource: ModelSourceCloud, ModelID: "default", ProviderID: "fake"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := normalizeOptions(tc.opts)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("normalizeOptions(%+v) error = %v, want nil", tc.opts, err)
				}
				return
			}
			if err == nil {
				t.Fatalf("normalizeOptions(%+v) succeeded, want error containing %q", tc.opts, tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("normalizeOptions error = %q, want it to contain %q", err.Error(), tc.wantErr)
			}
		})
	}
}

func TestStatusResponseCarriesCloud(t *testing.T) {
	resp := StatusResponse{
		Role:     RoleClient,
		Exposure: ExposureLoopback,
		Cloud:    CloudOptions{Join: true, URL: HostedURL},
	}
	raw, err := json.Marshal(resp)
	if err != nil {
		t.Fatalf("marshal StatusResponse: %v", err)
	}
	var got struct {
		Cloud struct {
			Join bool   `json:"join"`
			URL  string `json:"url"`
		} `json:"cloud"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("decode StatusResponse JSON: %v\n%s", err, raw)
	}
	if !got.Cloud.Join || got.Cloud.URL != HostedURL {
		t.Fatalf("status cloud = %+v, want join=true url=%q (body %s)", got.Cloud, HostedURL, raw)
	}
}

func TestDetectMarksAppliedStateComplete(t *testing.T) {
	t.Setenv("MEEPT_HOME", t.TempDir())
	ctx := context.Background()
	env := &RealEnv{}

	fresh, err := Detect(ctx, env)
	if err != nil {
		t.Fatalf("Detect fresh: %v", err)
	}
	if fresh.Complete {
		t.Fatal("fresh unapplied state reported Complete=true")
	}

	applied := &State{
		Role:      RoleServer,
		Exposure:  ExposureLAN,
		Cloud:     CloudOptions{Join: true, URL: HostedURL},
		UpdatedAt: time.Now().UTC(),
	}
	if err := SaveState(env, applied); err != nil {
		t.Fatalf("SaveState: %v", err)
	}
	got, err := Detect(ctx, env)
	if err != nil {
		t.Fatalf("Detect applied: %v", err)
	}
	if !got.Complete {
		t.Fatal("applied state reported Complete=false")
	}
	if got.Cloud != applied.Cloud {
		t.Fatalf("Detect cloud = %+v, want %+v", got.Cloud, applied.Cloud)
	}
}
