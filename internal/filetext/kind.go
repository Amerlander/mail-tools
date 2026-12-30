package filetext

import (
	"path"
	"strings"
)

// Kind of a file, as far as its text can be read
type Kind byte

const (
	None   Kind = iota // not read
	PDF                // its text, or what text recognition finds on a page without any
	Office             // Word, Excel, PowerPoint and OpenDocument, all of them XML in a zip
	Text               // plain text and tables as text
	Image              // text recognition
)

var kindByExt = map[string]Kind{
	".pdf":  PDF,
	".docx": Office, ".docm": Office, ".dotx": Office, ".xlsx": Office, ".xlsm": Office, ".xltx": Office,
	".pptx": Office, ".pptm": Office, ".ppsx": Office, ".potx": Office,
	".odt": Office, ".ods": Office, ".odp": Office, ".ott": Office, ".ots": Office, ".otp": Office,
	".txt": Text, ".csv": Text, ".tsv": Text, ".md": Text,
	".jpg": Image, ".jpeg": Image, ".jpe": Image, ".png": Image, ".gif": Image, ".bmp": Image, ".tif": Image, ".tiff": Image, ".webp": Image,
}

var kindByType = map[string]Kind{
	"application/pdf": PDF, "application/x-pdf": PDF,
	"application/vnd.openxmlformats-officedocument.wordprocessingml.document":   Office,
	"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet":         Office,
	"application/vnd.openxmlformats-officedocument.presentationml.presentation": Office,
	"application/vnd.oasis.opendocument.text":                                   Office,
	"application/vnd.oasis.opendocument.spreadsheet":                            Office,
	"application/vnd.oasis.opendocument.presentation":                           Office,
	"image/jpeg": Image, "image/png": Image, "image/gif": Image, "image/bmp": Image, "image/tiff": Image, "image/webp": Image,
}

// KindOf tells by name and type of an attachment how it is read. What is really in it, the reading process sees.
func KindOf(name, contentType string) Kind {
	ct := strings.ToLower(contentType)
	if k := kindByType[ct]; k == PDF {
		return PDF
	}
	ext := strings.ToLower(path.Ext(strings.TrimSpace(name)))
	if k := kindByExt[ext]; k != None {
		return k
	}
	// Much is sent as text/plain (firmware as .hex, say), so the type alone only counts for a file without an ending
	if ext == "" && (ct == "text/plain" || ct == "text/csv") {
		return Text
	}
	return kindByType[ct]
}
