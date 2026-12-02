package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type Environment string

const (
	EnvironmentDevelopment Environment = "development"
	EnvironmentProduction  Environment = "production"
)

// ResolveEnvironment treats only an explicit "dev" argument as development.
// All normal launches, including a double-clicked EXE, use production mode.
func ResolveEnvironment(args []string) Environment {
	for _, arg := range args {
		if arg == "dev" {
			return EnvironmentDevelopment
		}
	}
	return EnvironmentProduction
}

type ModulePaths struct {
	DataDir string
	CacheDir string
	LogsDir string
	// ImportsDir remains an alias of CacheDir for existing module constructors.
	ImportsDir string
	TempDir string
}

func (p Paths) ForModule(name string) (ModulePaths, error) {
	name = filepath.Clean(strings.TrimSpace(name))
	if name == "" || name == "." || name == ".." || filepath.Base(name) != name || strings.ContainsAny(name, "/\\") {
		return ModulePaths{}, fmt.Errorf("invalid module path segment %q", name)
	}
	return ModulePaths{
		DataDir: filepath.Join(p.PersistentDir, name),
		CacheDir: filepath.Join(p.CacheDir, name),
		LogsDir: filepath.Join(p.LogsDir, name),
		ImportsDir: filepath.Join(p.CacheDir, name),
		TempDir: filepath.Join(p.TempDir, name),
	}, nil
}

func (p Paths) ConfigPath(filename string) (string, error) {
	filename = strings.TrimSpace(filename)
	if filename == "" || filepath.Base(filename) != filename || !strings.HasSuffix(strings.ToLower(filename), ".json") {
		return "", fmt.Errorf("invalid local configuration filename %q", filename)
	}
	return filepath.Join(p.LocalDir, filename), nil
}

type Paths struct {
	// DataDir is the environment root retained for compatibility with existing
	// application-scoped stores (for example DPAPI credentials).
	DataDir       string
	DefaultDir    string
	LocalDir      string
	CacheDir      string
	LogsDir       string
	PersistentDir string
	// ImportsDir remains an alias of CacheDir for existing module constructors.
	ImportsDir    string
	TempDir       string
	SecureDir     string
	// LegacyDir is the former writable application directory used by installer
	// releases. It is empty for portable packages and development builds.
	LegacyDir string
}

// ResolvePaths calculates configuration locations without creating directories.
func ResolvePaths(env Environment, workingDir, applicationDir string) (Paths, error) {
	switch env {
	case EnvironmentDevelopment:
		if workingDir == "" {
			return Paths{}, fmt.Errorf("development workspace directory is empty")
		}
		return Paths{
			DataDir:       workingDir,
			DefaultDir:    filepath.Join(workingDir, "config", "default"),
			LocalDir:      filepath.Join(workingDir, "cache", "config", "local"),
			CacheDir:      filepath.Join(workingDir, "cache"),
			LogsDir:       filepath.Join(workingDir, "cache", "logs"),
			PersistentDir: filepath.Join(workingDir, "cache", "data"),
			ImportsDir:    filepath.Join(workingDir, "cache"),
			TempDir:       filepath.Join(workingDir, "cache", "temp"),
			SecureDir:     filepath.Join(workingDir, "cache", "secure"),
		}, nil
	case EnvironmentProduction:
		if applicationDir == "" {
			return Paths{}, fmt.Errorf("application directory is unavailable")
		}
		return Paths{
			DataDir:       applicationDir,
			LocalDir:      filepath.Join(applicationDir, "cache", "config", "local"),
			CacheDir:      filepath.Join(applicationDir, "cache"),
			LogsDir:       filepath.Join(applicationDir, "cache", "logs"),
			PersistentDir: filepath.Join(applicationDir, "cache", "data"),
			ImportsDir:    filepath.Join(applicationDir, "cache"),
			TempDir:       filepath.Join(applicationDir, "cache", "temp"),
			SecureDir:     filepath.Join(applicationDir, "cache", "secure"),
		}, nil
	default:
		return Paths{}, fmt.Errorf("unsupported environment %q", env)
	}
}

const (
	ProductionPackageInstaller = "installer"
	ProductionPackagePortable  = "portable"
)

// ResolveProductionPaths keeps portable data beside the executable, while
// installer data lives in the per-user roaming profile and survives app updates.
func ResolveProductionPaths(applicationDir, userConfigDir, packageType string) (Paths, error) {
	dataRoot := applicationDir
	if packageType == ProductionPackageInstaller {
		if strings.TrimSpace(userConfigDir) == "" {
			return Paths{}, fmt.Errorf("user configuration directory is unavailable")
		}
		dataRoot = filepath.Join(userConfigDir, "My-LiveHub")
	} else if packageType != ProductionPackagePortable {
		return Paths{}, fmt.Errorf("unsupported production package type %q", packageType)
	}
	paths, err := ResolvePaths(EnvironmentProduction, "", dataRoot)
	if err != nil {
		return Paths{}, err
	}
	if packageType == ProductionPackageInstaller {
		paths.LegacyDir = applicationDir
	}
	return paths, nil
}

// ResolveRuntimePaths keeps development data in the workspace. Portable
// production builds remain self-contained; installer builds use AppData.
func ResolveRuntimePaths(env Environment) (Paths, error) {
	workingDir, err := os.Getwd()
	if err != nil && env == EnvironmentDevelopment {
		return Paths{}, fmt.Errorf("resolve development workspace: %w", err)
	}
	if env == EnvironmentDevelopment {
		return ResolvePaths(env, workingDir, "")
	}
	if env != EnvironmentProduction {
		return Paths{}, fmt.Errorf("unsupported environment %q", env)
	}
	executable, err := os.Executable()
	if err != nil {
		return Paths{}, fmt.Errorf("resolve application executable: %w", err)
	}
	applicationDir := filepath.Dir(executable)
	packageType := ProductionPackagePortable
	if _, markerErr := os.Stat(filepath.Join(applicationDir, ".my-livehub-installed")); markerErr == nil {
		packageType = ProductionPackageInstaller
	}
	userConfigDir, err := os.UserConfigDir()
	if err != nil && packageType == ProductionPackageInstaller {
		return Paths{}, fmt.Errorf("resolve user configuration directory: %w", err)
	}
	return ResolveProductionPaths(applicationDir, userConfigDir, packageType)
}
