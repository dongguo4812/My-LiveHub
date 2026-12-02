package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/dongguo4812/My-LiveHub/app/internal/config"
)

func writeMigrationFixture(t *testing.T, root, relative, value string) string {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(relative))
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil { t.Fatal(err) }
	if err := os.WriteFile(path, []byte(value), 0o600); err != nil { t.Fatal(err) }
	return path
}

func assertMigrationFile(t *testing.T, path, want string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil { t.Fatalf("read migrated file %q: %v", path, err) }
	if string(data) != want { t.Fatalf("migrated file %q = %q, want %q", path, data, want) }
}

func TestMigrateProductionStorageMovesLegacyInstallerData(t *testing.T) {
	legacyRoot := t.TempDir()
	profileRoot := t.TempDir()
	paths, err := config.ResolveProductionPaths(legacyRoot, profileRoot, config.ProductionPackageInstaller)
	if err != nil { t.Fatal(err) }

	writeMigrationFixture(t, legacyRoot, "config/local/app.json", "config")
	writeMigrationFixture(t, legacyRoot, "secure/bilibili.dat", "credential")
	writeMigrationFixture(t, legacyRoot, "data/library/index.json", "persistent")
	writeMigrationFixture(t, legacyRoot, "imports/live2d/custom/model.json", "model")
	writeMigrationFixture(t, legacyRoot, "logs/my-livehub-2026-12-01.log", "log")
	writeMigrationFixture(t, legacyRoot, "modules/tft/data/history/matches.json", "tft-history")
	writeMigrationFixture(t, legacyRoot, "modules/tft/cache/icons/index.json", "tft-cache")
	writeMigrationFixture(t, legacyRoot, "modules/tft/logs/tft.log", "tft-log")
	writeMigrationFixture(t, legacyRoot, "modules/lol_hex_display/data/state.json", "hex-state")
	writeMigrationFixture(t, legacyRoot, "modules/lol_hex_display/screenshots/inbox/game.png", "screenshot")
	writeMigrationFixture(t, legacyRoot, "cache/media-resources/catalog.json", "media-catalog")
	writeMigrationFixture(t, legacyRoot, "cache/live2d/models/legacy/model.json", "legacy-model")
	writeMigrationFixture(t, legacyRoot, "cache/config/local/accidental.json", "misplaced-config")
	writeMigrationFixture(t, legacyRoot, "cache/logs/accidental.log", "misplaced-log")
	writeMigrationFixture(t, paths.DataDir, "cache/config/local/appdata-accidental.json", "appdata-misplaced-config")
	writeMigrationFixture(t, paths.DataDir, "cache/logs/appdata-accidental.log", "appdata-misplaced-log")
	writeMigrationFixture(t, legacyRoot, "cache/disposable.bin", "disposable")

	migrateProductionStorage(paths)

	checks := map[string]string{
		filepath.Join(paths.LocalDir, "app.json"): "config",
		filepath.Join(paths.SecureDir, "bilibili.dat"): "credential",
		filepath.Join(paths.PersistentDir, "library", "index.json"): "persistent",
		filepath.Join(paths.CacheDir, "live2d", "custom", "model.json"): "model",
		filepath.Join(paths.LogsDir, "my-livehub-2026-12-01.log"): "log",
		filepath.Join(paths.LocalDir, "accidental.json"): "misplaced-config",
		filepath.Join(paths.LogsDir, "accidental.log"): "misplaced-log",
		filepath.Join(paths.LocalDir, "appdata-accidental.json"): "appdata-misplaced-config",
		filepath.Join(paths.LogsDir, "appdata-accidental.log"): "appdata-misplaced-log",
		filepath.Join(paths.CacheDir, "tft", "history", "matches.json"): "tft-history",
		filepath.Join(paths.CacheDir, "tft", "icons", "index.json"): "tft-cache",
		filepath.Join(paths.LogsDir, "tft", "tft.log"): "tft-log",
		filepath.Join(paths.CacheDir, "lolhex", "state.json"): "hex-state",
		filepath.Join(paths.CacheDir, "lolhex", "screenshots", "inbox", "game.png"): "screenshot",
		filepath.Join(paths.PersistentDir, "media-resources", "catalog.json"): "media-catalog",
		filepath.Join(paths.CacheDir, "live2d", "models", "legacy", "model.json"): "legacy-model",
	}
	for path, want := range checks { assertMigrationFile(t, path, want) }
	if _, err := os.Stat(filepath.Join(legacyRoot, "cache", "disposable.bin")); err != nil {
		t.Fatalf("disposable cache should remain untouched during data migration: %v", err)
	}
}

func TestMigrateProductionStorageDoesNotOverwriteConflicts(t *testing.T) {
	legacyRoot := t.TempDir()
	profileRoot := t.TempDir()
	paths, err := config.ResolveProductionPaths(legacyRoot, profileRoot, config.ProductionPackageInstaller)
	if err != nil { t.Fatal(err) }
	legacy := writeMigrationFixture(t, legacyRoot, "secure/token.dat", "legacy")
	current := writeMigrationFixture(t, paths.DataDir, "secure/token.dat", "current")

	migrateProductionStorage(paths)

	assertMigrationFile(t, current, "current")
	assertMigrationFile(t, legacy, "legacy")
}

func TestMigrateProductionStorageSkipsPortablePackages(t *testing.T) {
	root := t.TempDir()
	paths, err := config.ResolveProductionPaths(root, "", config.ProductionPackagePortable)
	if err != nil { t.Fatal(err) }
	writeMigrationFixture(t, root, "config/local/app.json", "portable")
	writeMigrationFixture(t, root, "imports/live2d/custom/model.json", "portable-model")
	migrateProductionStorage(paths)
	assertMigrationFile(t, filepath.Join(paths.LocalDir, "app.json"), "portable")
	assertMigrationFile(t, filepath.Join(paths.CacheDir, "live2d", "custom", "model.json"), "portable-model")
}
