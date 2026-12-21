package db

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The traffic store key is created once, sealed under the panel secret key
// like any secret setting, and survives a rotation of that key unchanged, so
// the captured headers it seals never need re-encryption.
func TestTrafficStoreKeyStableSealedAndRotated(t *testing.T) {
	prevBox := activeSecretBox.Load()
	prevTrace := trafficTraceKey.Load()
	t.Cleanup(func() {
		activeSecretBox.Store(prevBox)
		trafficTraceKey.Store(prevTrace)
	})
	d, err := Open(scratchDSN(t, "traffic_store_key"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	keyDir := t.TempDir()
	keyA, keyB := make([]byte, 32), make([]byte, 32)
	if _, err := rand.Read(keyA); err != nil {
		t.Fatal(err)
	}
	if _, err := rand.Read(keyB); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(keyDir, "secret.key"), []byte(base64.StdEncoding.EncodeToString(keyA)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ARTEX_SECRET_KEY", "")
	if err := d.InitSecrets(keyDir); err != nil {
		t.Fatal(err)
	}

	k1, err := d.TrafficStoreKey()
	if err != nil || len(k1) != 32 {
		t.Fatalf("TrafficStoreKey: %d bytes, %v", len(k1), err)
	}
	k2, err := d.TrafficStoreKey()
	if err != nil || !bytes.Equal(k1, k2) {
		t.Fatalf("second call returned another key (%v)", err)
	}
	var raw string
	if err := d.QueryRow(`SELECT value FROM settings WHERE key=$1`, SettingTrafficStoreKey).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if !isEncrypted(raw) || strings.Contains(raw, base64.StdEncoding.EncodeToString(k1)) {
		t.Fatalf("traffic store key stored in clear: %q", raw)
	}

	if _, _, err := d.RotateSecretKey(context.Background(), keyA, keyB, false); err != nil {
		t.Fatal(err)
	}
	k3, err := d.TrafficStoreKey()
	if err != nil || !bytes.Equal(k1, k3) {
		t.Fatalf("traffic store key changed across a secret key rotation (%v)", err)
	}
}
