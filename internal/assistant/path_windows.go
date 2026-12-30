package assistant

import (
	"path/filepath"

	"golang.org/x/sys/windows/registry"
)

// systemPath: PATH as a program started now would get it. That of this one is as old as the sign-in to Windows.
func systemPath() (out []string) {
	for _, at := range []struct {
		root registry.Key
		path string
	}{{registry.CURRENT_USER, `Environment`}, {registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Control\Session Manager\Environment`}} {
		k, err := registry.OpenKey(at.root, at.path, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		v, _, err := k.GetStringValue("Path")
		k.Close()
		if err != nil {
			continue
		}
		if x, err := registry.ExpandString(v); err == nil {
			v = x
		}
		out = append(out, filepath.SplitList(v)...)
	}
	return out
}
