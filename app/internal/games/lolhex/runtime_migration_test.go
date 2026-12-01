package lolhex

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMigrateLOLHexRuntimeDataPreservesBothSourceAndPackagedLayouts(t *testing.T) {
	legacy := t.TempDir()
	runtime := t.TempDir()
	write := func(path, value string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(legacy, "data", "state.json"), "source-state")
	write(filepath.Join(legacy, "data", "bar_accounts", "source.json"), "source-account")
	write(filepath.Join(legacy, "dist", "lol_hex_display", "data", "state.json"), "packaged-state")
	write(filepath.Join(legacy, "dist", "lol_hex_display", "data", "hex_assets.json"), "packaged-assets")

	if err := MigrateLOLHexRuntimeData(legacy, runtime); err != nil {
		t.Fatal(err)
	}
	read := func(path, want string) {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if string(data) != want {
			t.Fatalf("%s = %q, want %q", path, data, want)
		}
	}
	read(filepath.Join(runtime, "data", "state.json"), "source-state")
	read(filepath.Join(runtime, "dist", "lol_hex_display", "data", "state.json"), "packaged-state")
	read(filepath.Join(runtime, "dist", "lol_hex_display", "data", "bar_accounts", "source.json"), "source-account")
	read(filepath.Join(runtime, "dist", "lol_hex_display", "data", "hex_assets.json"), "packaged-assets")
}

func TestMigrateLOLHexRuntimeDataDoesNotOverwriteExistingDestination(t *testing.T) {
	legacy := t.TempDir()
	runtime := t.TempDir()
	source := filepath.Join(legacy, "data", "state.json")
	destination := filepath.Join(runtime, "data", "state.json")
	if err := os.MkdirAll(filepath.Dir(source), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(destination), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source, []byte("legacy"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(destination, []byte("current"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := MigrateLOLHexRuntimeData(legacy, runtime); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(destination)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "current" {
		t.Fatalf("existing destination was overwritten: %q", data)
	}
}
