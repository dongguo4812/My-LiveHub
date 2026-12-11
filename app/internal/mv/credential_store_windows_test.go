//go:build windows

package mv

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestDPAPICredentialStoreProtectsAndRestoresCredentials(t *testing.T) {
	dir := t.TempDir()
	store, err := NewDPAPICredentialStoreAt(dir)
	if err != nil {
		t.Fatal(err)
	}
	plain := []byte(`{"cookie":"MUSIC_U=credential-secret","user_id":"123"}`)
	if err := store.Save(plain); err != nil {
		t.Fatalf("save DPAPI credentials: %v", err)
	}
	path := filepath.Join(dir, "netease-mv-auth.dat")
	protected, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(protected) == 0 || bytes.Contains(protected, []byte("credential-secret")) {
		t.Fatal("credential file is empty or contains plaintext credentials")
	}
	restored, err := store.Load()
	if err != nil {
		t.Fatalf("load DPAPI credentials: %v", err)
	}
	if !bytes.Equal(restored, plain) {
		t.Fatalf("DPAPI round trip changed credentials: got %q", restored)
	}
	if err := store.Delete(); err != nil {
		t.Fatalf("delete DPAPI credentials: %v", err)
	}
	if _, err := store.Load(); err != ErrCredentialNotFound {
		t.Fatalf("expected missing credentials after delete, got %v", err)
	}
}
