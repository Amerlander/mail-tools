// Package home findet den Datenordner (accounts.json, vault.json, state/) und den Backup-Ordner, wie
// packages/core/src/home.js und resolveDataDir in packages/backup/src/service.js.
package home

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"mail-tools/internal/lang"
	"mail-tools/internal/macapp"
)

// Home ist der Datenordner von Mail-Tools.
type Home struct {
	Dir     string
	FromEnv bool // MAIL_TOOLS_HOME gesetzt (so startet die heutige .exe den Node-Server)
}

// Resolve: MAIL_TOOLS_HOME, sonst der Ordner dieser Datei (portabel wie die .exe), bei der App des Mac
// ~/Library/Application Support/Mail-Tools (internal/macapp). Bei go run und go test
// liegt die Datei in einem temporaeren Build-Ordner, dann gilt der aktuelle Ordner.
func Resolve() (Home, error) {
	if h := os.Getenv("MAIL_TOOLS_HOME"); h != "" {
		dir, err := filepath.Abs(h)
		return Home{Dir: dir, FromEnv: true}, err
	}
	exe, err := os.Executable()
	if err != nil {
		return Home{}, err
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	if _, ok := macapp.Root(exe); ok && runtime.GOOS == "darwin" {
		conf, err := os.UserConfigDir()
		return Home{Dir: filepath.Join(conf, "Mail-Tools")}, err
	}
	dir := filepath.Dir(exe)
	if isGoBuildDir(dir) {
		if dir, err = os.Getwd(); err != nil {
			return Home{}, err
		}
	}
	return Home{Dir: dir}, nil
}

func isGoBuildDir(dir string) bool {
	tmp, err := filepath.Abs(os.TempDir())
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(tmp, dir)
	return err == nil && strings.HasPrefix(rel, "go-build")
}

// DataDir ist der Backup-Ordner und woher er kommt (Anzeige in der Oberflaeche).
type DataDir struct {
	Path   string `json:"path"`
	Source string `json:"source"`
}

// ResolveDataDir wie resolveDataDir: MAIL_BACKUP_DIR > <homeDir>/backup.config.json {dataDir} > <homeDir>/MAIL.
// homeDir ist der Datenordner von Mail-Tools, getenv meist os.Getenv.
func ResolveDataDir(getenv func(string) string, homeDir string) (DataDir, error) {
	if d := getenv("MAIL_BACKUP_DIR"); d != "" {
		p, err := resolve("", d)
		return DataDir{p, "MAIL_BACKUP_DIR"}, err
	}
	configFile := filepath.Join(homeDir, "backup.config.json")
	if b, err := os.ReadFile(configFile); err == nil {
		var conf any
		if err := json.Unmarshal(b, &conf); err != nil {
			return DataDir{}, lang.Errorf("backup.config.json ist kein gültiges JSON: %v", err)
		}
		if m, ok := conf.(map[string]any); ok {
			if d, ok := m["dataDir"].(string); ok && d != "" {
				p, err := resolve(homeDir, d)
				return DataDir{p, "backup.config.json"}, err
			}
		}
	}
	return DataDir{filepath.Join(homeDir, "MAIL"), "Standard"}, nil
}

// resolve wie path.resolve(base, p): absolut und bereinigt; unter Windows ist "\x" relativ zum Laufwerk von base.
func resolve(base, p string) (string, error) {
	if filepath.IsAbs(p) {
		return filepath.Clean(p), nil
	}
	if base == "" {
		return filepath.Abs(p)
	}
	if runtime.GOOS == "windows" && (strings.HasPrefix(p, `\`) || strings.HasPrefix(p, "/")) {
		return filepath.Clean(filepath.VolumeName(base) + p), nil
	}
	return filepath.Abs(filepath.Join(base, p))
}
