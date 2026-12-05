package config

import (
	"path/filepath"
	"testing"
)

func TestResolveDevelopmentPaths(t *testing.T) {
	root := filepath.Clean(filepath.Join("workspace", "My-LiveHub"))
	paths, err := ResolvePaths(EnvironmentDevelopment, root, "")
	if err != nil { t.Fatal(err) }
	want := map[string]string{
		"config": filepath.Join(root, "config", "local"),
		"cache": filepath.Join(root, "cache"),
		"logs": filepath.Join(root, "logs"),
		"temp": filepath.Join(root, "cache", "temp"),
		"secure": filepath.Join(root, "cache", "secure"),
	}
	got := map[string]string{
		"config": paths.LocalDir, "cache": paths.CacheDir, "logs": paths.LogsDir,
		"temp": paths.TempDir, "secure": paths.SecureDir,
	}
	for key, expected := range want { if got[key] != expected { t.Errorf("%s path = %q, want %q", key, got[key], expected) } }
}

func TestPathsForModuleUsesUnifiedCacheRoot(t *testing.T) {
	paths, err := ResolvePaths(EnvironmentDevelopment, "workspace", "")
	if err != nil { t.Fatal(err) }
	module, err := paths.ForModule("tft")
	if err != nil { t.Fatal(err) }
	if module.CacheDir != filepath.Join("workspace", "cache", "tft") ||
		module.LogsDir != filepath.Join("workspace", "logs") ||
		module.TempDir != filepath.Join("workspace", "cache", "temp", "tft") {
		t.Fatalf("unexpected module paths: %+v", module)
	}
	if _, err := paths.ForModule("../outside"); err == nil { t.Fatal("expected invalid module path to fail") }
}

func TestResolveProductionPathsRemainApplicationRelative(t *testing.T) {
	root := filepath.Clean(filepath.Join("release", "My-LiveHub"))
	paths, err := ResolvePaths(EnvironmentProduction, "", root)
	if err != nil { t.Fatal(err) }
	if paths.DataDir != root || paths.LocalDir != filepath.Join(root, "config", "local") { t.Fatalf("unexpected production roots: %+v", paths) }
}

func TestResolveProductionInstallerPathsUseUserProfile(t *testing.T) {
	applicationDir := filepath.Join("users", "tester", "AppData", "Local", "Programs", "My-LiveHub")
	userConfigDir := filepath.Join("users", "tester", "AppData", "Roaming")
	paths, err := ResolveProductionPaths(applicationDir, userConfigDir, ProductionPackageInstaller)
	if err != nil { t.Fatal(err) }
	root := filepath.Join(userConfigDir, "My-LiveHub")
	if paths.DataDir != root || paths.LocalDir != filepath.Join(root, "config", "local") ||
		paths.CacheDir != filepath.Join(root, "cache") || paths.SecureDir != filepath.Join(root, "cache", "secure") {
		t.Fatalf("unexpected installer paths: %+v", paths)
	}
}

func TestResolveProductionPortablePathsStayBesideExecutable(t *testing.T) {
	applicationDir := filepath.Join("portable", "My-LiveHub")
	paths, err := ResolveProductionPaths(applicationDir, "unused", ProductionPackagePortable)
	if err != nil { t.Fatal(err) }
	if paths.DataDir != applicationDir || paths.LocalDir != filepath.Join(applicationDir, "config", "local") { t.Fatalf("unexpected portable paths: %+v", paths) }
}

func TestResolveProductionPathsRejectUnknownPackageType(t *testing.T) {
	if _, err := ResolveProductionPaths("app", "profile", "unknown"); err == nil { t.Fatal("expected unknown package type to fail") }
}
