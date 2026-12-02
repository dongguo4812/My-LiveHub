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
		"data": filepath.Join(root, "data"),
		"imports": filepath.Join(root, "imports"),
		"temp": filepath.Join(root, "temp"),
		"secure": filepath.Join(root, "secure"),
	}
	got := map[string]string{"config":paths.LocalDir,"cache":paths.CacheDir,"logs":paths.LogsDir,"data":paths.PersistentDir,"imports":paths.ImportsDir,"temp":paths.TempDir,"secure":paths.SecureDir}
	for key, expected := range want { if got[key] != expected { t.Errorf("%s path = %q, want %q", key, got[key], expected) } }
}

func TestResolveProductionPathsRemainApplicationRelative(t *testing.T) {
	root := filepath.Clean(filepath.Join("release", "My-LiveHub"))
	paths, err := ResolvePaths(EnvironmentProduction, "", root)
	if err != nil { t.Fatal(err) }
	if paths.DataDir != root || paths.LocalDir != filepath.Join(root,"config","local") { t.Fatalf("legacy production roots changed: %+v", paths) }
}
