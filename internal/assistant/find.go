package assistant

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Where a program is. Mail-Tools started at sign-in may know another PATH than the terminal: one from before the installation, on a Mac hardly any. So
// the PATH of the system as it is now counts too (systemPath), and the places the installers use.

// place is a program to start: exe with these arguments before all others.
type place struct {
	exe    string
	before []string
}

// npmPackage and npmCodex: the folders of the programs below that of the npm scripts.
var (
	npmPackage = filepath.Join("node_modules", "@anthropic-ai", "claude-code")
	npmCodex   = filepath.Join("node_modules", "@openai", "codex")
)

func claudeDirs() []string {
	user, _ := os.UserHomeDir()
	under := func(base string, parts ...string) string {
		if base == "" {
			return ""
		}
		return filepath.Join(append([]string{base}, parts...)...)
	}
	if runtime.GOOS == "windows" {
		local := os.Getenv("LOCALAPPDATA")
		return []string{under(user, ".local", "bin"), under(os.Getenv("APPDATA"), "npm"), under(local, "Microsoft", "WinGet", "Links"), under(local, "Volta", "bin"),
			under(user, "scoop", "shims"), under(user, ".claude", "local"), under(os.Getenv("ProgramFiles"), "nodejs")}
	}
	dirs := []string{under(user, ".local", "bin"), "/opt/homebrew/bin", "/usr/local/bin", under(user, ".claude", "local"), under(user, ".npm-global", "bin"), under(user, ".volta", "bin")}
	nvm, _ := filepath.Glob(under(user, ".nvm", "versions", "node", "*", "bin"))
	return append(dirs, nvm...)
}

func findClaude(dirs []string) (place, bool) { return findProgram("claude", npmPackage, dirs) }
func findCodex(dirs []string) (place, bool)  { return findProgram("codex", npmCodex, dirs) }

// findProgram looks through these folders in order. pkg: its folder where npm has installed it.
func findProgram(name, pkg string, dirs []string) (place, bool) {
	seen := map[string]bool{}
	for _, dir := range dirs {
		if dir == "" || !filepath.IsAbs(dir) || seen[strings.ToLower(filepath.Clean(dir))] { // a relative one would depend on where Mail-Tools was started
			continue
		}
		seen[strings.ToLower(filepath.Clean(dir))] = true
		if runtime.GOOS != "windows" {
			if f, err := os.Stat(filepath.Join(dir, name)); err == nil && f.Mode().IsRegular() && f.Mode()&0o111 != 0 {
				return place{exe: filepath.Join(dir, name)}, true
			}
			continue
		}
		if isFile(filepath.Join(dir, name+".exe")) {
			return place{exe: filepath.Join(dir, name+".exe")}, true
		}
		if isFile(filepath.Join(dir, name+".cmd")) {
			if p, ok := fromNpm(name, pkg, dir, dirs); ok {
				return p, true
			}
		}
	}
	return place{}, false
}

// fromNpm finds what the script claude.cmd in dir starts, and starts that itself: a script runs in cmd.exe, which reads special characters in
// arguments in ways of its own.
func fromNpm(name, pkgDir, dir string, dirs []string) (place, bool) {
	folder := filepath.Join(dir, pkgDir)
	raw, err := os.ReadFile(filepath.Join(folder, "package.json"))
	if err != nil {
		return place{}, false
	}
	var pkg struct{ Bin json.RawMessage }
	var one string
	var many map[string]string
	if json.Unmarshal(raw, &pkg) != nil {
		return place{}, false
	}
	if json.Unmarshal(pkg.Bin, &one) != nil && json.Unmarshal(pkg.Bin, &many) == nil {
		one = many[name]
	}
	file := filepath.Join(folder, filepath.FromSlash(one))
	switch {
	case one == "" || !isFile(file):
		return place{}, false
	case strings.EqualFold(filepath.Ext(file), ".exe"):
		return place{exe: file}, true
	}
	for _, d := range append([]string{dir}, dirs...) {
		if node := filepath.Join(d, "node.exe"); d != "" && filepath.IsAbs(d) && isFile(node) {
			return place{exe: node, before: []string{file}}, true
		}
	}
	return place{}, false
}

func isFile(name string) bool {
	f, err := os.Stat(name)
	return err == nil && !f.IsDir() && f.Size() > 0
}

// codexSearch: its installer for Windows has a place of its own.
func codexSearch() []string {
	dirs := searchDirs()
	if local := os.Getenv("LOCALAPPDATA"); runtime.GOOS == "windows" && local != "" {
		dirs = append(dirs, filepath.Join(local, "Programs", "OpenAI", "Codex", "bin"))
	}
	return dirs
}

// searchDirs: PATH of this program, of the system, and the usual places.
func searchDirs() []string {
	return append(append(filepath.SplitList(os.Getenv("PATH")), systemPath()...), claudeDirs()...)
}
