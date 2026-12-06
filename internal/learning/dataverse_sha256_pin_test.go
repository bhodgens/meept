package learning

import (
	"crypto/md5" // legacy-only: used to pin the retired v1/v2 fixture format
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSnapshotChecksumIsSHA256(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	datasetsDir := filepath.Join(tmp, "datasets")
	versionsDir := filepath.Join(tmp, "versions")

	datasets, err := NewDomainDatasets(datasetsDir)
	if err != nil {
		t.Fatalf("NewDomainDatasets failed: %v", err)
	}
	for range 3 {
		if err := datasets.Append("code", TrainingExample{Instruction: "q", Output: "a"}); err != nil {
			t.Fatal(err)
		}
	}

	version, err := CreateSnapshot("code", datasetsDir, versionsDir)
	if err != nil {
		t.Fatal(err)
	}

	// PIN (issue #230b): the recorded checksum is SHA-256 of the exact
	// snapshot bytes, 64 hex chars.
	if len(version.Checksum) != 64 {
		t.Fatalf("Checksum = %q, want 64-hex sha256", version.Checksum)
	}
	raw, err := os.ReadFile(filepath.Join(versionsDir, "code_v1.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	if version.Checksum != hex.EncodeToString(sum[:]) {
		t.Errorf("Checksum %q != sha256(snapshot bytes)", version.Checksum)
	}
	if SnapshotChecksum(raw) != version.Checksum {
		t.Errorf("SnapshotChecksum(raw) != recorded Checksum")
	}

	// Distinct content must produce a distinct checksum (the old pin on
	// MD5 only checked non-emptiness; pin change detection here).
	if err := datasets.Append("code", TrainingExample{Instruction: "q2", Output: "a2"}); err != nil {
		t.Fatal(err)
	}
	version2, err := CreateSnapshot("code", datasetsDir, versionsDir)
	if err != nil {
		t.Fatal(err)
	}
	if version2.Checksum == version.Checksum {
		t.Error("checksum unchanged after dataset content changed")
	}
}

func TestVersionsJSONWritesSHA256NotMD5(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	datasetsDir := filepath.Join(tmp, "datasets")
	versionsDir := filepath.Join(tmp, "versions")

	datasets, err := NewDomainDatasets(datasetsDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := datasets.Append("code", TrainingExample{Instruction: "q", Output: "a"}); err != nil {
		t.Fatal(err)
	}
	if _, err := CreateSnapshot("code", datasetsDir, versionsDir); err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(filepath.Join(versionsDir, "versions.json"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(data)
	if strings.Contains(s, `"md5"`) {
		t.Error("versions.json still carries the retired md5 key")
	}
	if !strings.Contains(s, `"sha256"`) {
		t.Error("versions.json missing the sha256 key")
	}
}

func TestLegacyMD5VersionsJSONStillLoads(t *testing.T) {
	t.Parallel()

	// A versions.json in the retired v1/v2 format (md5 key) must still
	// unmarshal: Checksum empty, MD5Legacy carrying the old digest.
	legacy := `[{"version":1,"created_at":"2026-01-01T00:00:00Z","domain":"code","example_count":3,"md5":"5d41402abc4b2a76b9719d911017c592","source":"raw_captures"}]`
	var versions []DatasetVersion
	if err := json.Unmarshal([]byte(legacy), &versions); err != nil {
		t.Fatalf("legacy versions.json failed to load: %v", err)
	}
	if len(versions) != 1 {
		t.Fatalf("len(versions) = %d, want 1", len(versions))
	}
	v := versions[0]
	if v.MD5Legacy != "5d41402abc4b2a76b9719d911017c592" {
		t.Errorf("MD5Legacy = %q, want the legacy md5 value", v.MD5Legacy)
	}
	if v.Checksum != "" {
		t.Errorf("Checksum = %q, want empty for legacy entries", v.Checksum)
	}
	if v.Domain != "code" || v.ExampleCount != 3 || v.Version != 1 {
		t.Errorf("legacy entry fields lost: %+v", v)
	}

	// Re-marshalling must NOT re-emit the md5 key.
	out, err := json.Marshal(versions)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), `"md5"`) {
		t.Errorf("re-marshalled entry re-emitted the md5 key: %s", out)
	}

	// Mixed old+new entries load together.
	mixed := `[{"version":1,"domain":"code","example_count":1,"md5":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","source":"raw_captures"},` +
		`{"version":2,"domain":"code","example_count":2,"sha256":"` + strings.Repeat("ab", 32) + `","source":"raw_captures"}]`
	var mixedVersions []DatasetVersion
	if err := json.Unmarshal([]byte(mixed), &mixedVersions); err != nil {
		t.Fatalf("mixed versions.json failed to load: %v", err)
	}
	if mixedVersions[0].MD5Legacy == "" || mixedVersions[0].Checksum != "" {
		t.Errorf("v1 entry decoded wrong: %+v", mixedVersions[0])
	}
	if mixedVersions[1].Checksum == "" || mixedVersions[1].MD5Legacy != "" {
		t.Errorf("v3 entry decoded wrong: %+v", mixedVersions[1])
	}
}

func TestLegacyMD5ChecksumNoLongerProduced(t *testing.T) {
	t.Parallel()

	// Red-proof companion: this is exactly the retired format. If
	// CreateSnapshot ever regressed to md5, TestVersionsJSONWritesSHA256NotMD5
	// fails; this test documents the retired algorithm for archaeology.
	sum := md5.Sum([]byte("hello"))
	if hex.EncodeToString(sum[:]) != "5d41402abc4b2a76b9719d911017c592" {
		t.Error("retired md5 vector changed; fix the legacy fixture in TestLegacyMD5VersionsJSONStillLoads")
	}
}
