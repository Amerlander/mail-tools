package umzug

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// FindPlaces asks Windows for the folders of the user who is signed in.
func FindPlaces() Places {
	known := func(id *windows.KNOWNFOLDERID) string {
		p, _ := windows.KnownFolderPath(id, 0)
		return p
	}
	user, _ := os.UserHomeDir()
	p := Places{User: user, StartMenu: known(windows.FOLDERID_Programs)}
	p.Downloads = []string{known(windows.FOLDERID_Downloads)} // may lie on another drive
	if user != "" {
		p.Downloads = append(p.Downloads, filepath.Join(user, "Downloads"))
	}
	p.Temp = []string{os.TempDir()}
	if win, err := windows.GetWindowsDirectory(); err == nil {
		p.Temp = append(p.Temp, filepath.Join(win, "Temp"))
	}
	if local := known(windows.FOLDERID_LocalAppData); local != "" {
		p.Temp = append(p.Temp, filepath.Join(local, "Temp"))
		p.Caches = []string{filepath.Join(local, "Mail-Tools")} // PDFium translated for this processor (internal/filetext)
	}
	p.Synced = syncRoots()
	return p
}

// syncRoots: the folders that synchronising programs have registered with Windows (OneDrive, Nextcloud, Dropbox, iCloud …),
// and OneDrive's own variables.
func syncRoots() []string {
	var out []string
	for _, k := range []string{"OneDrive", "OneDriveConsumer", "OneDriveCommercial"} {
		if d := os.Getenv(k); d != "" {
			out = append(out, d)
		}
	}
	const path = `SOFTWARE\Microsoft\Windows\CurrentVersion\Explorer\SyncRootManager`
	roots, err := registry.OpenKey(registry.LOCAL_MACHINE, path, registry.ENUMERATE_SUB_KEYS)
	if err != nil {
		return out
	}
	defer roots.Close()
	names, _ := roots.ReadSubKeyNames(-1)
	for _, n := range names {
		k, err := registry.OpenKey(registry.LOCAL_MACHINE, path+`\`+n+`\UserSyncRoots`, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		users, _ := k.ReadValueNames(-1)
		for _, u := range users {
			if d, _, err := k.GetStringValue(u); err == nil && d != "" {
				out = append(out, d)
			}
		}
		k.Close()
	}
	return out
}
