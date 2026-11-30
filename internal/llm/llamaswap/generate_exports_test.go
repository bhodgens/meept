package llamaswap

// Unit pins for the EXPORTED model-ID rule (ModelIDFor) and the Generated.Cmds
// map. The frozen gate files pin the C2 golden shape; this file pins the
// machinery consumers (the daemon F-D8 gate) now call directly instead of
// mirroring: the ID rule per polarity and Cmds == the emitted `cmd:` lines.

import (
	"strings"
	"testing"
)

func TestModelIDForExplicitKeyPassthrough(t *testing.T) {
	if got := ModelIDFor("some-override", "prov-a", "extract"); got != "extract" {
		t.Fatalf("ModelIDFor = %q, want verbatim key %q", got, "extract")
	}
}

func TestModelIDForDefaultWithOverride(t *testing.T) {
	if got := ModelIDFor("classifier", "prov-a", "default"); got != "classifier" {
		t.Fatalf("ModelIDFor = %q, want the provider's default_model override %q", got, "classifier")
	}
}

func TestModelIDForDefaultWithoutOverrideSlugs(t *testing.T) {
	// <providerID>-<key> slugged: lowercase, non-alphanumeric runs -> single
	// dash, leading/trailing dashes trimmed.
	if got, want := ModelIDFor("", "Local GGUF", "default"), "local-gguf-default"; got != want {
		t.Fatalf("ModelIDFor = %q, want slug %q", got, want)
	}
	if got, want := ModelIDFor("", "mlx--lm", "default"), "mlx-lm-default"; got != want {
		t.Fatalf("ModelIDFor = %q, want collapsed-dash slug %q", got, want)
	}
	if got := ModelIDFor("", "-trim-", "default"); got != "trim-default" {
		t.Fatalf("ModelIDFor = %q, want leading dash trimmed", got)
	}
}

func TestGeneratedCmdsMatchEmittedYAMLCmdLines(t *testing.T) {
	providers, modelsCfg, swap := genFixture(t)
	gen, err := Generate(providers, modelsCfg, swap, nil)
	if err != nil || gen == nil {
		t.Fatalf("Generate: err=%v gen=%v", err, gen)
	}
	if len(gen.Cmds) != len(gen.ModelIDs) {
		t.Fatalf("len(Cmds) = %d, want %d (one per generated model ID)", len(gen.Cmds), len(gen.ModelIDs))
	}
	for _, line := range strings.Split(string(gen.YAML), "\n") {
		if v, ok := strings.CutPrefix(line, "    cmd: "); ok {
			id := strings.TrimSpace(strings.Split(strings.TrimPrefix(line, "    "), ":")[0])
			// Recover the entry's model ID from the preceding lines by
			// structure: the cmd line follows the `  <id>:` line. Instead of
			// re-parsing, verify per-ID membership below and check this cmd
			// line exists in Cmds.
			found := false
			for _, cmd := range gen.Cmds {
				if cmd == v {
					found = true
					break
				}
			}
			if !found {
				t.Errorf("emitted cmd line %q not found in Generated.Cmds", v)
			}
			_ = id
		}
	}
	for id, cmd := range gen.Cmds {
		if !strings.Contains(string(gen.YAML), "  "+id+":\n    cmd: "+cmd+"\n") {
			t.Errorf("Cmds[%q] = %q does not match the emitted YAML entry", id, cmd)
		}
	}
	// The port transform is visible in every cmd: ${PORT} sentinel present,
	// no --host tokens.
	for id, cmd := range gen.Cmds {
		if !strings.Contains(cmd, "${PORT}") {
			t.Errorf("Cmds[%q] = %q missing the ${PORT} sentinel", id, cmd)
		}
		if strings.Contains(cmd, "--host") {
			t.Errorf("Cmds[%q] = %q still carries a --host token", id, cmd)
		}
	}
}
