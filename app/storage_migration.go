package main

import (
	"log"
	"os"
	"path/filepath"

	"github.com/dongguo4812/My-LiveHub/app/internal/config"
	"github.com/dongguo4812/My-LiveHub/app/internal/storage"
)

// migrateDevelopmentStorage preserves data written by earlier dev builds while
// moving module-owned writable directories into the centralized workspace tree.
func migrateDevelopmentStorage(paths config.Paths) {
	tftPaths, err := paths.ForModule("tft")
	if err != nil { log.Printf("resolve legacy TFT storage paths: %v", err); return }
	hexPaths, err := paths.ForModule("lolhex")
	if err != nil { log.Printf("resolve legacy LOL Hex storage paths: %v", err); return }

	moveDir := func(source, destination string) {
		moved, conflicts, moveErr := storage.MoveDirectoryContents(source, destination)
		if moveErr != nil { log.Printf("migrate development directory %q -> %q: %v", source, destination, moveErr); return }
		if moved > 0 || conflicts > 0 { log.Printf("development storage migration %q -> %q: moved=%d conflicts=%d", source, destination, moved, conflicts) }
	}
	moveFile := func(source, destination string) {
		moved, conflict, moveErr := storage.MoveFileIfMissing(source, destination)
		if moveErr != nil { log.Printf("migrate development file %q -> %q: %v", source, destination, moveErr); return }
		if moved || conflict { log.Printf("development storage file migration %q -> %q: moved=%t conflict=%t", source, destination, moved, conflict) }
	}

	// Merge the former imports directory into the single cache root.
	moveDir(filepath.Join(paths.DataDir, "imports"), paths.CacheDir)
	// Restore config and logs accidentally nested by the previous path layout.
	moveDir(filepath.Join(paths.CacheDir, "config", "local"), paths.LocalDir)
	moveDir(filepath.Join(paths.CacheDir, "logs"), paths.LogsDir)

	// TFT used both the old source-relative runtime root and the interim
	// workspace/tft root. Only its known writable subdirectories are moved.
	interimTFTRoot := filepath.Join(paths.DataDir, "tft")
	for _, legacyRoot := range []string{
		interimTFTRoot,
		filepath.Join(paths.DataDir, "internal", "games", "tft"),
	} {
		moveDir(filepath.Join(legacyRoot, "data"), tftPaths.DataDir)
		moveDir(filepath.Join(legacyRoot, "cache"), tftPaths.CacheDir)
		moveDir(filepath.Join(legacyRoot, "logs"), tftPaths.LogsDir)
	}
	removeEmptyDirectory(interimTFTRoot)

	// Hex card state and match history are persistent data; downloaded icons,
	// indexes, and screenshots are stored under the module cache directory.
	legacyHexData := filepath.Join(paths.DataDir, "internal", "games", "lolhex", "data")
	moveFile(filepath.Join(legacyHexData, "state.json"), filepath.Join(hexPaths.DataDir, "state.json"))
	moveDir(filepath.Join(legacyHexData, "bar_accounts"), filepath.Join(hexPaths.DataDir, "bar_accounts"))
	moveFile(filepath.Join(legacyHexData, "bar_active_account.json"), filepath.Join(hexPaths.DataDir, "bar_active_account.json"))
	moveFile(filepath.Join(legacyHexData, "bar_config.json"), filepath.Join(paths.LocalDir, "lol_hex_bar.json"))
	moveFile(filepath.Join(legacyHexData, "hex_assets.json"), filepath.Join(hexPaths.CacheDir, "hex_assets.json"))
	moveFile(filepath.Join(legacyHexData, "hex_icon_sources.json"), filepath.Join(hexPaths.CacheDir, "hex_icon_sources.json"))
	moveDir(filepath.Join(legacyHexData, "hex_icons"), filepath.Join(hexPaths.CacheDir, "hex_icons"))
	moveDir(filepath.Join(legacyHexData, "bar_champion_icons"), filepath.Join(hexPaths.CacheDir, "bar_champion_icons"))
	legacyHexRoot := filepath.Join(paths.DataDir, "internal", "games", "lolhex")
	moveDir(filepath.Join(legacyHexRoot, "logs"), hexPaths.LogsDir)
	moveDir(filepath.Join(legacyHexRoot, "screenshots"), filepath.Join(hexPaths.ImportsDir, "screenshots"))
	removeEmptyDirectory(legacyHexData)

	// Merge the remaining former top-level data directories into cache after
	// module-specific legacy paths have been migrated.
	moveDir(filepath.Join(paths.DataDir, "data"), paths.CacheDir)
	moveDir(filepath.Join(paths.DataDir, "secure"), paths.SecureDir)
	moveDir(filepath.Join(paths.DataDir, "temp"), paths.TempDir)
	removeEmptyDirectory(filepath.Join(paths.CacheDir, "live2d"))
}

func removeEmptyDirectory(path string) {
	entries, err := os.ReadDir(path)
	if err != nil || len(entries) != 0 { return }
	_ = os.Remove(path)
}


// migrateProductionStorage moves data from pre-centralized installer releases
// beside the executable into the per-user AppData root. Conflicts are never
// overwritten; they remain in the legacy directory and are reported in logs.
func migrateProductionStorage(paths config.Paths) {
	if paths.LegacyDir == "" || filepath.Clean(paths.LegacyDir) == filepath.Clean(paths.DataDir) {
		moveDir := func(source, destination string) {
			if filepath.Clean(source) == filepath.Clean(destination) { return }
			moved, conflicts, err := storage.MoveDirectoryContents(source, destination)
			if err != nil { log.Printf("migrate production storage %q -> %q: %v", source, destination, err); return }
			if moved > 0 || conflicts > 0 { log.Printf("production storage migration %q -> %q: moved=%d conflicts=%d", source, destination, moved, conflicts) }
		}
		for _, item := range []struct{ old, destination string }{
			{"config/local", paths.LocalDir}, {"data", paths.CacheDir},
			{"logs", paths.LogsDir}, {"secure", paths.SecureDir},
			{"temp", paths.TempDir}, {"imports", paths.CacheDir},
		} { moveDir(filepath.Join(paths.DataDir, filepath.FromSlash(item.old)), item.destination) }
		moveDir(filepath.Join(paths.CacheDir, "config", "local"), paths.LocalDir)
		moveDir(filepath.Join(paths.CacheDir, "logs"), paths.LogsDir)
		return
	}
	moveDir := func(source, destination string) {
		moved, conflicts, err := storage.MoveDirectoryContents(source, destination)
		if err != nil { log.Printf("migrate installer storage %q -> %q: %v", source, destination, err); return }
		if moved > 0 || conflicts > 0 { log.Printf("installer storage migration %q -> %q: moved=%d conflicts=%d", source, destination, moved, conflicts) }
	}
	moveFile := func(source, destination string) {
		moved, conflict, err := storage.MoveFileIfMissing(source, destination)
		if err != nil { log.Printf("migrate installer file %q -> %q: %v", source, destination, err); return }
		if moved || conflict { log.Printf("installer storage file migration %q -> %q: moved=%t conflict=%t", source, destination, moved, conflict) }
	}
	moveDir(filepath.Join(paths.DataDir, "cache", "config", "local"), paths.LocalDir)
	moveDir(filepath.Join(paths.DataDir, "cache", "logs"), paths.LogsDir)
	// Earlier installer builds may also have written the misplaced paths beside the executable.
	moveDir(filepath.Join(paths.LegacyDir, "cache", "config", "local"), paths.LocalDir)
	moveDir(filepath.Join(paths.LegacyDir, "cache", "logs"), paths.LogsDir)

	// Application-level settings, credentials, persistent records, and historical
	// logs are retained. The former imports directory is merged into cache below.
	for _, item := range []struct{ old, destination string }{
		{"config/local", paths.LocalDir}, {"data", paths.PersistentDir},
		{"logs", paths.LogsDir}, {"secure", paths.SecureDir},
		{"temp", paths.TempDir}, {"imports", paths.CacheDir},
	} { moveDir(filepath.Join(paths.LegacyDir, filepath.FromSlash(item.old)), item.destination) }
	// Also migrate data created by earlier installer versions in the roaming root.
	for _, item := range []struct{ old, destination string }{
		{"config/local", paths.LocalDir}, {"data", paths.PersistentDir},
		{"logs", paths.LogsDir}, {"secure", paths.SecureDir}, {"temp", paths.TempDir},
	} { moveDir(filepath.Join(paths.DataDir, filepath.FromSlash(item.old)), item.destination) }

	tftPaths, err := paths.ForModule("tft")
	if err != nil { log.Printf("resolve installer TFT migration paths: %v", err); return }
	legacyTFT := filepath.Join(paths.LegacyDir, "modules", "tft")
	moveDir(filepath.Join(legacyTFT, "data"), tftPaths.DataDir)
	moveDir(filepath.Join(legacyTFT, "cache"), tftPaths.CacheDir)
	moveDir(filepath.Join(legacyTFT, "logs"), tftPaths.LogsDir)

	hexPaths, err := paths.ForModule("lolhex")
	if err != nil { log.Printf("resolve installer Hex migration paths: %v", err); return }
	for _, legacyRoot := range []string{
		filepath.Join(paths.LegacyDir, "modules", "lol_hex_display"),
		filepath.Join(paths.LegacyDir, "modules", "lol_hex_display", "dist", "lol_hex_display"),
	} {
		legacyData := filepath.Join(legacyRoot, "data")
		moveFile(filepath.Join(legacyData, "state.json"), filepath.Join(hexPaths.DataDir, "state.json"))
		moveDir(filepath.Join(legacyData, "bar_accounts"), filepath.Join(hexPaths.DataDir, "bar_accounts"))
		moveFile(filepath.Join(legacyData, "bar_active_account.json"), filepath.Join(hexPaths.DataDir, "bar_active_account.json"))
		moveFile(filepath.Join(legacyData, "bar_config.json"), filepath.Join(paths.LocalDir, "lol_hex_bar.json"))
		moveFile(filepath.Join(legacyData, "hex_assets.json"), filepath.Join(hexPaths.CacheDir, "hex_assets.json"))
		moveFile(filepath.Join(legacyData, "hex_icon_sources.json"), filepath.Join(hexPaths.CacheDir, "hex_icon_sources.json"))
		moveDir(filepath.Join(legacyData, "hex_icons"), filepath.Join(hexPaths.CacheDir, "hex_icons"))
		moveDir(filepath.Join(legacyData, "bar_champion_icons"), filepath.Join(hexPaths.CacheDir, "bar_champion_icons"))
		moveDir(filepath.Join(legacyRoot, "logs"), hexPaths.LogsDir)
		moveDir(filepath.Join(legacyRoot, "screenshots"), filepath.Join(hexPaths.ImportsDir, "screenshots"))
	}
	moveDir(filepath.Join(paths.LegacyDir, "cache", "media-resources"), filepath.Join(paths.CacheDir, "media-resources"))
	moveDir(filepath.Join(paths.LegacyDir, "cache", "live2d", "models"), filepath.Join(paths.ImportsDir, "live2d", "models"))
}
