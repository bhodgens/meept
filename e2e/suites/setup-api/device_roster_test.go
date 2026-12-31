//go:build e2e

// Device roster timestamps (issue #582): auth.Key carries a persisted
// created_at so the setup device roster reads it from the store instead of
// relying on an in-memory map that is empty after a daemon restart.
//
// Pinned:
//   - auth.AddKeyWithRole stamps CreatedAt in UTC and it survives a save/load
//     round trip through the JSON5 users store;
//   - a legacy users file without created_at loads unchanged (CreatedAt nil)
//     and still accepts new keys with a timestamp;
//   - pair/code -> pair/exchange -> GET /api/v1/setup/devices renders
//     created_at from the persisted key, and the on-disk store holds it.
package setupapi

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/auth"
)

func TestAuthKeyCreatedAtRoundTrip(t *testing.T) {
	path := t.TempDir() + "/users.json5"
	st, err := auth.NewStore(path)
	if err != nil {
		t.Fatalf("device-roster: NewStore: %v", err)
	}
	user, err := st.AddUser("devices")
	if err != nil {
		t.Fatalf("device-roster: AddUser: %v", err)
	}
	before := time.Now().UTC().Add(-time.Second)
	if _, err := st.AddKeyWithRole(user.ID, "laptop", nil, auth.KeyRoleHuman); err != nil {
		t.Fatalf("device-roster: AddKeyWithRole: %v", err)
	}
	after := time.Now().UTC().Add(time.Second)

	users := st.ListUsers()
	if len(users) != 1 || len(users[0].Keys) != 1 {
		t.Fatalf("device-roster: store holds %d users, want 1 user with 1 key", len(users))
	}
	created := users[0].Keys[0].CreatedAt
	if created == nil {
		t.Fatalf("device-roster: AddKeyWithRole did not set CreatedAt")
	}
	if created.IsZero() {
		t.Fatalf("device-roster: CreatedAt is the zero time")
	}
	if created.Location() != time.UTC {
		t.Fatalf("device-roster: CreatedAt location = %v, want UTC", created.Location())
	}
	if created.Before(before) || created.After(after) {
		t.Fatalf("device-roster: CreatedAt %v outside [%v, %v]", created, before, after)
	}
	wantSec := created.Unix()

	// Reopen the file: created_at must round-trip through JSON5.
	reopened, err := auth.NewStore(path)
	if err != nil {
		t.Fatalf("device-roster: reopen NewStore: %v", err)
	}
	rusers := reopened.ListUsers()
	if len(rusers) != 1 || len(rusers[0].Keys) != 1 {
		t.Fatalf("device-roster: reopened store holds %d users, want 1 user with 1 key", len(rusers))
	}
	rcreated := rusers[0].Keys[0].CreatedAt
	if rcreated == nil {
		t.Fatalf("device-roster: CreatedAt lost after reopen")
	}
	if rcreated.Unix() != wantSec {
		t.Fatalf("device-roster: reopened CreatedAt = %v, want unix %d", rcreated, wantSec)
	}
}

func TestAuthLegacyStoreLoadsWithoutCreatedAt(t *testing.T) {
	path := t.TempDir() + "/users.json5"
	legacy := `{"users":[{"id":"user-legacy","name":"human","keys":[{"id":"key-legacy","hash":"` +
		sha256Hex("legacy-raw-key-00000000000000000000000000000000000000") +
		`","label":"old","role":"human"}]}]}`
	if err := os.WriteFile(path, []byte(legacy), 0o600); err != nil {
		t.Fatalf("device-roster: seed legacy store: %v", err)
	}
	st, err := auth.NewStore(path)
	if err != nil {
		t.Fatalf("device-roster: NewStore legacy: %v", err)
	}
	users := st.ListUsers()
	if len(users) != 1 || len(users[0].Keys) != 1 {
		t.Fatalf("device-roster: legacy store loaded %d users, want 1 with 1 key", len(users))
	}
	if users[0].Keys[0].CreatedAt != nil {
		t.Fatalf("device-roster: legacy key CreatedAt = %v, want nil", users[0].Keys[0].CreatedAt)
	}
	// A new key added to a legacy store gets a timestamp; the old key stays nil.
	if _, err := st.AddKeyWithRole(users[0].ID, "new", nil, auth.KeyRoleHuman); err != nil {
		t.Fatalf("device-roster: AddKeyWithRole on legacy store: %v", err)
	}
	after := st.ListUsers()
	if len(after[0].Keys) != 2 {
		t.Fatalf("device-roster: legacy store now has %d keys, want 2", len(after[0].Keys))
	}
	if after[0].Keys[0].CreatedAt != nil {
		t.Fatalf("device-roster: legacy key CreatedAt changed to %v", after[0].Keys[0].CreatedAt)
	}
	if after[0].Keys[1].CreatedAt == nil || after[0].Keys[1].CreatedAt.IsZero() {
		t.Fatalf("device-roster: new key on legacy store has no CreatedAt")
	}
}

func TestSetupDeviceRosterCreatedAt(t *testing.T) {
	s := startSetupAPI(t)
	base := s.HTTPBaseURL()

	// Mint a pairing code on the local plane.
	status, body := doRequest(t, base, http.MethodPost, "/api/v1/setup/pair/code", s.humanKey, nil)
	if status != http.StatusOK {
		t.Fatalf("device-roster: POST pair/code = %d (%s), want 200", status, body)
	}
	code := stringField(t, "pair code", decodeJSON(t, "pair code", body), "code")
	if strings.TrimSpace(code) == "" {
		t.Fatalf("device-roster: pair/code returned empty code (body: %s)", body)
	}

	// Exchange the code from loopback with a device name.
	before := time.Now().UTC().Add(-5 * time.Second)
	status, body = doRequest(t, base, http.MethodPost, "/api/v1/setup/pair/exchange", "",
		map[string]any{"code": code, "device_name": "e2e-laptop"})
	if status != http.StatusOK {
		t.Fatalf("device-roster: POST pair/exchange = %d (%s), want 200", status, body)
	}
	deviceID := stringField(t, "pair exchange", decodeJSON(t, "pair exchange", body), "device_id")
	if strings.TrimSpace(deviceID) == "" {
		t.Fatalf("device-roster: pair/exchange returned empty device_id (body: %s)", body)
	}
	after := time.Now().UTC().Add(5 * time.Second)

	// The roster must render created_at from the persisted key.
	status, body = doRequest(t, base, http.MethodGet, "/api/v1/setup/devices", s.humanKey, nil)
	if status != http.StatusOK {
		t.Fatalf("device-roster: GET setup/devices = %d (%s), want 200", status, body)
	}
	obj := decodeJSON(t, "setup devices", body)
	rawDevices, ok := obj["devices"]
	if !ok {
		t.Fatalf("device-roster: devices response missing devices (keys: %v)", mapKeys(obj))
	}
	var devices []struct {
		ID        string `json:"id"`
		Name      string `json:"name"`
		CreatedAt string `json:"created_at"`
	}
	if err := json.Unmarshal(rawDevices, &devices); err != nil {
		t.Fatalf("device-roster: decode devices: %v (body: %s)", err, body)
	}
	var found *struct {
		ID        string `json:"id"`
		Name      string `json:"name"`
		CreatedAt string `json:"created_at"`
	}
	for i := range devices {
		if devices[i].ID == deviceID {
			found = &devices[i]
			break
		}
	}
	if found == nil {
		t.Fatalf("device-roster: device %q not present in roster (body: %s)", deviceID, body)
	}
	if found.Name != "e2e-laptop" {
		t.Fatalf("device-roster: device name = %q, want e2e-laptop", found.Name)
	}
	if strings.TrimSpace(found.CreatedAt) == "" {
		t.Fatalf("device-roster: device %q has no created_at in roster (body: %s)", deviceID, body)
	}
	ts, err := time.Parse(time.RFC3339, found.CreatedAt)
	if err != nil {
		t.Fatalf("device-roster: created_at %q is not RFC3339: %v", found.CreatedAt, err)
	}
	if ts.Before(before) || ts.After(after) {
		t.Fatalf("device-roster: created_at %v outside [%v, %v]", ts, before, after)
	}

	// The timestamp must be persisted in the users store, not just held in
	// process memory.
	onDisk, err := auth.NewStore(s.usersFile)
	if err != nil {
		t.Fatalf("device-roster: open users store on disk: %v", err)
	}
	var stored *time.Time
	for _, u := range onDisk.ListUsers() {
		for _, k := range u.Keys {
			if k.ID == deviceID {
				stored = k.CreatedAt
			}
		}
	}
	if stored == nil {
		t.Fatalf("device-roster: device key %q on disk has no created_at", deviceID)
	}
	if stored.Unix() != ts.Unix() {
		t.Fatalf("device-roster: persisted created_at %v != roster created_at %v", stored, ts)
	}
}
