package main

import (
	"bytes"
	"encoding/binary"
	"encoding/xml"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"mail-tools/internal/desktop"
	"mail-tools/internal/macapp"
	"mail-tools/internal/update"
)

// signEnv: the identity to sign the app with, „Developer ID Application: …“ of an Apple developer account. Without one the
// app is sealed but nobody vouches for it („ad hoc“).
const signEnv = "MAIL_TOOLS_MAC_SIGN"

// buildMac makes dist/Mail-Tools.app for both processors of the Mac and packs it for a release.
func buildMac(ldflags, version string) (archive string, err error) {
	app := filepath.Join("dist", macapp.Name)
	if err := os.RemoveAll(app); err != nil {
		return "", err
	}
	tmp, err := os.MkdirTemp("", "mail-tools-mac-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	arm, intel := filepath.Join(tmp, "arm64"), filepath.Join(tmp, "amd64")
	if err := goBuild("darwin", "arm64", ldflags, arm); err != nil {
		return "", err
	}
	if err := goBuild("darwin", "amd64", ldflags, intel); err != nil {
		return "", err
	}
	exe := macapp.Exe(app)
	if err := os.MkdirAll(filepath.Dir(exe), 0o755); err != nil {
		return "", err
	}
	if err := universal(exe, intel, arm); err != nil {
		return "", err
	}
	icon, err := icns()
	if err != nil {
		return "", err
	}
	for name, b := range map[string][]byte{"Info.plist": infoPlist(version), "Resources/AppIcon.icns": icon} {
		p := filepath.Join(app, "Contents", filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return "", err
		}
		if err := os.WriteFile(p, b, 0o644); err != nil {
			return "", err
		}
	}
	if err := sign(app); err != nil {
		return "", err
	}
	archive = filepath.Join("dist", update.MacAsset)
	return archive, pack(app, archive)
}

// sign seals the app. Only a Mac can: without the seal macOS calls a downloaded app damaged and offers no way to open it.
func sign(app string) error {
	if runtime.GOOS != "darwin" {
		fmt.Println("macos          nicht versiegelt: Das geht nur auf einem Mac. Zum Ausprobieren reicht es, zum Herunterladen nicht.")
		return nil
	}
	args := []string{"--force", "--sign", "-", app}
	if id := os.Getenv(signEnv); id != "" {
		args = []string{"--force", "--options", "runtime", "--timestamp", "--entitlements", "cmd/build/entitlements.plist", "--sign", id, app}
	}
	if out, err := exec.Command("codesign", args...).CombinedOutput(); err != nil {
		return fmt.Errorf("codesign: %w\n%s", err, out)
	}
	return nil
}

func infoPlist(version string) []byte {
	v := strings.TrimPrefix(version, "v")
	if v == "" {
		v = "0.0.0" // a build of one's own
	}
	var b bytes.Buffer
	b.WriteString(xml.Header + `<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
`)
	for _, kv := range [][2]string{
		{"CFBundleIdentifier", macapp.ID}, {"CFBundleName", "Mail-Tools"}, {"CFBundleDisplayName", "Mail-Tools"},
		{"CFBundleExecutable", filepath.Base(macapp.Exe(""))}, {"CFBundleIconFile", "AppIcon"}, {"CFBundlePackageType", "APPL"},
		{"CFBundleInfoDictionaryVersion", "6.0"}, {"CFBundleShortVersionString", v}, {"CFBundleVersion", v},
		{"CFBundleDevelopmentRegion", "de"}, {"LSMinimumSystemVersion", "12.0"}, // what Go 1.26 needs
		{"LSApplicationCategoryType", "public.app-category.productivity"},
		// macOS asks this only for a mail server in the owner's own network
		{"NSLocalNetworkUsageDescription", "Mail-Tools braucht das nur, wenn dein Mailserver in deinem eigenen Netzwerk steht."},
	} {
		fmt.Fprintf(&b, "\t<key>%s</key>\n\t<string>%s</string>\n", kv[0], kv[1])
	}
	// LSUIElement: in the menu bar only, not in the Dock. LSAppNapIsDisabled: the schedule runs on although no window is open.
	b.WriteString(`	<key>CFBundleLocalizations</key>
	<array>
		<string>de</string>
	</array>
	<key>LSUIElement</key>
	<true/>
	<key>LSAppNapIsDisabled</key>
	<true/>
	<key>NSHighResolutionCapable</key>
	<true/>
</dict>
</plist>
`)
	return b.Bytes()
}

// universal puts the programs for both processors into one file (what lipo does): a table, then each at a round address.
func universal(out, intel, arm string) error {
	const align = 14 // 2^14, the page size of Apple's own processors
	type part struct{ CPU, Sub, Offset, Size, Align uint32 }
	parts := []part{{CPU: 0x01000007, Sub: 3, Align: align}, {CPU: 0x0100000c, Sub: 0, Align: align}}
	var body bytes.Buffer
	for i, f := range []string{intel, arm} {
		b, err := os.ReadFile(f)
		if err != nil {
			return err
		}
		for (body.Len()+1<<align)%(1<<align) != 0 {
			body.WriteByte(0)
		}
		parts[i].Offset, parts[i].Size = uint32(body.Len()+1<<align), uint32(len(b))
		body.Write(b)
	}
	var head bytes.Buffer
	binary.Write(&head, binary.BigEndian, []uint32{0xcafebabe, uint32(len(parts))})
	binary.Write(&head, binary.BigEndian, parts)
	head.Write(make([]byte, 1<<align-head.Len()))
	return os.WriteFile(out, append(head.Bytes(), body.Bytes()...), 0o755)
}

// icns: the symbol in the sizes that macOS wants. Apple leaves a margin around the shape. The two smallest are not PNG but
// ARGB: macOS takes a PNG there for raw colours and shows noise.
func icns() ([]byte, error) {
	var body bytes.Buffer
	for _, s := range []struct {
		kind string
		px   int
	}{{"ic04", 16}, {"ic05", 32}, {"ic11", 32}, {"ic12", 64}, {"ic07", 128}, {"ic13", 256}, {"ic08", 256}, {"ic14", 512}, {"ic09", 512}, {"ic10", 1024}} {
		img := image.NewNRGBA(image.Rect(0, 0, s.px, s.px))
		inner := s.px * 224 / 256 // the symbol has a small margin of its own
		at := (s.px - inner) / 2
		draw.Draw(img, image.Rect(at, at, at+inner, at+inner), desktop.Symbol(inner, desktop.NoDot), image.Point{}, draw.Src)
		var b bytes.Buffer
		if s.kind == "ic04" || s.kind == "ic05" {
			writeARGB(&b, img)
		} else if err := png.Encode(&b, img); err != nil {
			return nil, err
		}
		body.WriteString(s.kind)
		binary.Write(&body, binary.BigEndian, uint32(8+b.Len()))
		body.Write(b.Bytes())
	}
	var out bytes.Buffer
	out.WriteString("icns")
	binary.Write(&out, binary.BigEndian, uint32(8+body.Len()))
	out.Write(body.Bytes())
	return out.Bytes(), nil
}

// writeARGB: one channel after the other, in runs of up to 128 bytes, each with its length less one in front.
func writeARGB(b *bytes.Buffer, img *image.NRGBA) {
	b.WriteString("ARGB")
	for _, channel := range []int{3, 0, 1, 2} {
		var bytes []byte
		for i := channel; i < len(img.Pix); i += 4 {
			bytes = append(bytes, img.Pix[i])
		}
		for run := range slices.Chunk(bytes, 128) {
			b.WriteByte(byte(len(run) - 1))
			b.Write(run)
		}
	}
}

// pack zips the app alone: what the updates take.
func pack(app, archive string) error {
	files, err := appFiles(app)
	if err != nil {
		return err
	}
	return writeZip(archive, files)
}

// appFiles: the app as it lies in a ZIP, a folder at its top.
func appFiles(app string) (files []packed, err error) {
	err = filepath.WalkDir(app, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(filepath.Dir(app), p)
		if err != nil {
			return err
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		mode := fs.FileMode(0o644)
		if p == macapp.Exe(app) {
			mode = 0o755
		}
		files = append(files, packed{filepath.ToSlash(rel), mode, fi.ModTime(), opens(p)})
		return nil
	})
	return files, err
}
