package config

import (
	"os"
	"path/filepath"
	"testing"
)

// TestDefaultConfig_PrefilterCentroidHead pins issue #34's compatibility
// contract: the shipped defaults keep the legacy Stage-0 behavior intact.
// Head must be "knn" (the unanimity gate) and the champion gate numbers
// must be present but inert until an operator opts in.
func TestDefaultConfig_PrefilterCentroidHead(t *testing.T) {
	c := DefaultConfig()
	pf := c.Orchestrator.Prefilter
	if pf.Enabled {
		t.Fatal("classifier_prefilter.enabled must default to false (unchanged)")
	}
	if pf.Head != "knn" {
		t.Errorf("prefilter head default = %q, want knn (unanimity gate stays the shipped default)", pf.Head)
	}
	if pf.Threshold != 0.70 {
		t.Errorf("prefilter threshold default = %v, want 0.70 (unchanged)", pf.Threshold)
	}
	if pf.CentroidFloor != 0.60 {
		t.Errorf("centroid_floor default = %v, want 0.60 (iter-16 champion)", pf.CentroidFloor)
	}
	if pf.CentroidMargin != 0.030 {
		t.Errorf("centroid_margin default = %v, want 0.030 (iter-16 champion)", pf.CentroidMargin)
	}
}

// TestLoadJSON5_ClassifierPrefilterCentroidKeys verifies the new json5
// keys (head / centroid_floor / centroid_margin) parse onto the real
// Config type — the operator opt-in path (daemon -c).
func TestLoadJSON5_ClassifierPrefilterCentroidKeys(t *testing.T) {
	path := filepath.Join(t.TempDir(), "meept.json5")
	content := `{
  "orchestrator": {
    "classifier_prefilter": {
      "enabled": true,
      "head": "centroid",
      "centroid_floor": 0.65,
      "centroid_margin": 0.05,
    },
  },
}`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	c := DefaultConfig()
	if err := LoadJSON5(path, c); err != nil {
		t.Fatalf("LoadJSON5: %v", err)
	}
	pf := c.Orchestrator.Prefilter
	if pf.Head != "centroid" {
		t.Errorf("head = %q, want centroid", pf.Head)
	}
	if pf.CentroidFloor != 0.65 {
		t.Errorf("centroid_floor = %v, want 0.65", pf.CentroidFloor)
	}
	if pf.CentroidMargin != 0.05 {
		t.Errorf("centroid_margin = %v, want 0.05", pf.CentroidMargin)
	}
}

// TestMeeptTemplate_PrefilterCentroidKeys keeps the shipped template
// honest: it parses the new keys with the champion defaults and still
// ships the legacy head (opt-in rule). Mirrors
// TestMeeptTemplate_ClassifierPrefilterBlock.
func TestMeeptTemplate_PrefilterCentroidKeys(t *testing.T) {
	const templatePath = "../../config/meept.json5"
	if _, err := os.Stat(templatePath); err != nil {
		t.Skipf("template not found from test cwd: %v", err)
	}
	abs, err := filepath.Abs(templatePath)
	if err != nil {
		t.Fatal(err)
	}
	c := DefaultConfig()
	if err := LoadJSON5(abs, c); err != nil {
		t.Fatalf("template meept.json5 failed to parse: %v", err)
	}
	pf := c.Orchestrator.Prefilter
	if pf.Head != "knn" {
		t.Errorf("template ships head %q; must ship the legacy knn head", pf.Head)
	}
	if pf.CentroidFloor != 0.60 {
		t.Errorf("template centroid_floor = %v, want 0.60", pf.CentroidFloor)
	}
	if pf.CentroidMargin != 0.030 {
		t.Errorf("template centroid_margin = %v, want 0.030", pf.CentroidMargin)
	}
}
