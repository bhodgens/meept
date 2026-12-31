//go:build e2e && setup_pending

// Package setupcredentials covers the C3 credential resolution order and the
// #574 pin: credential store entry > process env var > $MEEPT_HOME/env
// script, and a provider whose only credential lives in the store is not
// dropped by the empty-key check and sends that key on the wire.
package setupcredentials

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/llm"
)

const seedModels = `{
  model: "fake/fake-model",
  providers: {
    fake: {
      api: "openai",
      options: {
        baseURL: "%s",
        apiKey: %s,
      },
      models: {
        "fake-model": {
          name: "Fake Model",
          context_limit: 4096,
          max_output: 512,
          capabilities: ["completion"],
        },
      },
    },
  },
}
`

// writeModels seeds the user models.json5 under home with the given baseURL
// and apiKey JSON5 expression (e.g. `"${FAKE_API_KEY}"` or `""`).
func writeModels(t *testing.T, home, baseURL, apiKeyExpr string) string {
	t.Helper()
	path := filepath.Join(home, "models.json5")
	body := strings.Replace(seedModels, "%s", baseURL, 1)
	body = strings.Replace(body, "%s", apiKeyExpr, 1)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	return path
}

// writeEnvScript writes the executable $MEEPT_HOME/env resolver script that
// answers FAKE_API_KEY with sk-script and exits nonzero for anything else.
func writeEnvScript(t *testing.T, home string) {
	t.Helper()
	script := "#!/bin/sh\n" +
		"if [ \"$1\" = \"FAKE_API_KEY\" ]; then\n" +
		"  echo sk-script\n" +
		"  exit 0\n" +
		"fi\n" +
		"exit 1\n"
	path := filepath.Join(home, "env")
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatalf("write env script %s: %v", path, err)
	}
	if err := os.Chmod(path, 0o700); err != nil {
		t.Fatalf("chmod env script %s: %v", path, err)
	}
}

func apiKeyOf(t *testing.T, path, providerID string) string {
	t.Helper()
	cfg, err := llm.LoadProvidersConfig(path)
	if err != nil {
		t.Fatalf("LoadProvidersConfig(%s): %v", path, err)
	}
	provider, ok := cfg.Providers[providerID]
	if !ok {
		t.Fatalf("loaded config has no %q provider: %+v", providerID, cfg.Providers)
	}
	return provider.Options.APIKey
}

// setup-credentials-01: the frozen resolution order is store > env > env
// script. The store key wins over both; with no store key the process env
// wins over the script; with neither, the $MEEPT_HOME/env script supplies the
// key.
func TestCredentialResolutionOrder(t *testing.T) {
	home := t.TempDir()
	t.Setenv("MEEPT_HOME", home)
	path := writeModels(t, home, "http://fake.invalid/v1", `"${FAKE_API_KEY}"`)
	writeEnvScript(t, home)

	t.Cleanup(func() {
		llm.SetCredentialStore(nil)
		llm.SetEnvScriptResolver(nil)
	})

	// Case 1: store key beats env key and env-script key.
	t.Setenv("FAKE_API_KEY", "sk-env")
	store, err := llm.NewCredentialStore(home)
	if err != nil {
		t.Fatalf("NewCredentialStore(%s): %v", home, err)
	}
	if err := store.Set("fake", "sk-store"); err != nil {
		t.Fatalf("credential store Set(fake): %v", err)
	}
	llm.SetCredentialStore(store)
	llm.SetEnvScriptResolver(llm.NewEnvScriptResolver())
	if got := apiKeyOf(t, path, "fake"); got != "sk-store" {
		t.Fatalf("apiKey with store+env+script = %q, want the credential-store key sk-store", got)
	}

	// Case 2: no store entry for the provider — the process env key wins over
	// the env script.
	emptyDir := t.TempDir()
	if err := os.MkdirAll(emptyDir, 0o700); err != nil {
		t.Fatalf("mkdir empty store dir: %v", err)
	}
	emptyStore, err := llm.NewCredentialStore(emptyDir)
	if err != nil {
		t.Fatalf("NewCredentialStore(%s): %v", emptyDir, err)
	}
	llm.SetCredentialStore(emptyStore)
	llm.SetEnvScriptResolver(llm.NewEnvScriptResolver())
	if got := apiKeyOf(t, path, "fake"); got != "sk-env" {
		t.Fatalf("apiKey with env+script = %q, want the process env key sk-env", got)
	}

	// Case 3: no store entry and no process env key — the $MEEPT_HOME/env
	// script supplies the key.
	unsetEnv(t, "FAKE_API_KEY")
	llm.SetCredentialStore(emptyStore)
	llm.SetEnvScriptResolver(llm.NewEnvScriptResolver())
	if got := apiKeyOf(t, path, "fake"); got != "sk-script" {
		t.Fatalf("apiKey with script only = %q, want the env-script key sk-script", got)
	}
}

// unsetEnv removes name from the process environment for the rest of the test.
// If the test previously called t.Setenv(name, ...), its cleanup still
// restores the original value at test end.
func unsetEnv(t *testing.T, name string) {
	t.Helper()
	if err := os.Unsetenv(name); err != nil {
		t.Fatalf("unsetenv %s: %v", name, err)
	}
}

// setup-credentials-02: the #574 pin. models.json5 leaves apiKey empty while
// the credential store holds the key; provider resolution must overlay the
// stored key (so the empty-key check does not drop the provider), and an
// actual chat call against a local test server must carry it as the Bearer
// token.
func TestProviderCallUsesStoredCredential(t *testing.T) {
	const storeKey = "sk-store-only"

	home := t.TempDir()
	t.Setenv("MEEPT_HOME", home)
	unsetEnv(t, "FAKE_API_KEY")

	authCh := make(chan string, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case authCh <- r.Header.Get("Authorization"):
		default:
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"chatcmpl-e2e","object":"chat.completion","model":"fake-model",`+
			`"choices":[{"index":0,"message":{"role":"assistant","content":"pong"},"finish_reason":"stop"}],`+
			`"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`)
	}))
	t.Cleanup(srv.Close)

	path := writeModels(t, home, srv.URL+"/v1", `""`)

	store, err := llm.NewCredentialStore(home)
	if err != nil {
		t.Fatalf("NewCredentialStore(%s): %v", home, err)
	}
	if err := store.Set("fake", storeKey); err != nil {
		t.Fatalf("credential store Set(fake): %v", err)
	}
	llm.SetCredentialStore(store)
	t.Cleanup(func() { llm.SetCredentialStore(nil) })

	cfg, err := llm.LoadProvidersConfig(path)
	if err != nil {
		t.Fatalf("LoadProvidersConfig(%s): %v", path, err)
	}
	provider, ok := cfg.Providers["fake"]
	if !ok {
		t.Fatalf("loaded config has no fake provider: %+v", cfg.Providers)
	}
	if provider.Options.APIKey != storeKey {
		t.Fatalf("provider apiKey = %q, want the credential-store key %q (model file left it empty)", provider.Options.APIKey, storeKey)
	}

	mc := llm.ResolveModelRef("fake/fake-model", cfg)
	if mc == nil {
		t.Fatal("ResolveModelRef(fake/fake-model) returned nil; the provider/empty-key check dropped a store-credentialed provider")
	}
	if mc.APIKey != storeKey {
		t.Fatalf("resolved ModelConfig.APIKey = %q, want store key %q", mc.APIKey, storeKey)
	}

	client := llm.NewClient(mc)
	resp, err := client.Chat(context.Background(), []llm.ChatMessage{{Role: llm.RoleUser, Content: "ping"}})
	if err != nil {
		t.Fatalf("Chat with stored credential: %v", err)
	}
	if resp == nil {
		t.Fatal("Chat returned nil response")
	}

	select {
	case got := <-authCh:
		if got != "Bearer "+storeKey {
			t.Fatalf("Authorization header = %q, want %q", got, "Bearer "+storeKey)
		}
	default:
		t.Fatal("provider server received no request; stored credential never reached the provider call")
	}
}
