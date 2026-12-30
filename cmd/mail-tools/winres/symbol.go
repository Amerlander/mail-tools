//go:build ignore

// symbol: schreibt winres/mail-tools.ico (Symbol der Datei, dieselbe Zeichnung wie das Tray-Symbol).
// Aufruf ueber go generate, siehe konsole_windows.go.
package main

import (
	"bytes"
	"encoding/binary"
	"image/png"
	"log"
	"os"

	"mail-tools/internal/desktop"
)

func main() {
	// 16 bis 64: Listen, Taskleiste und Benachrichtigungen bei 100 bis 200 % Skalierung; 256: grosse Ansicht im Explorer
	groessen := []int{16, 20, 24, 32, 40, 48, 64, 256}
	kopf, bilder := new(bytes.Buffer), new(bytes.Buffer)
	schreibe := func(v any) { binary.Write(kopf, binary.LittleEndian, v) }
	schreibe([]uint16{0, 1, uint16(len(groessen))})
	for _, g := range groessen {
		start := bilder.Len()
		if err := png.Encode(bilder, desktop.Symbol(g, desktop.NoDot)); err != nil {
			log.Fatal(err)
		}
		schreibe([]uint8{uint8(g), uint8(g), 0, 0}) // 256 steht als 0
		schreibe([]uint16{1, 32})
		schreibe([]uint32{uint32(bilder.Len() - start), uint32(6 + 16*len(groessen) + start)})
	}
	if err := os.WriteFile("winres/mail-tools.ico", append(kopf.Bytes(), bilder.Bytes()...), 0o644); err != nil {
		log.Fatal(err)
	}
}
