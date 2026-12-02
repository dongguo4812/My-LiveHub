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
	live2DPaths, err := paths.ForModule("live2d")
	if err != nil { log.Printf("resolve legacy Live2D storage paths: %v", err); return }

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

	// Hex card state and match history are persistent data; downloaded icons
	// and indexes are disposable cache; screenshots remain user-owned imports.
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

	// These were previously stored below cache/ despite being persistent or
	// user-imported content.
	moveDir(filepath.Join(paths.CacheDir, "media-resources"), filepath.Join(paths.PersistentDir, "media-resources"))
	moveDir(filepath.Join(paths.CacheDir, "live2d", "models"), filepath.Join(live2DPaths.ImportsDir, "models"))
	removeEmptyDirectory(filepath.Join(paths.CacheDir, "live2d"))
}

func removeEmptyDirectory(path string) {
	entries, err := os.ReadDir(path)
	if err != nil || len(entries) != 0 { return }
	_ = os.Remove(path)
}
