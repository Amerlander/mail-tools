// Package search ist die Volltextsuche (bisher packages/search, Node) in Go: Index in SQLite mit FTS5 ueber
// modernc.org/sqlite (reines Go, ohne cgo), gleiches Schema, Faltung (fold.go), Anfrage (query.go), unscharfe Suche in
// Stufen samt Nachbau der fuzzysort-Teilfolge (fuzzy.go, fuzzysort.go), Ordnerbaum ueber Konten (folders.go),
// Indexer (indexer.go), Suchdienst mit Index-Job (search.go) und Vorschau mit bluemonday (message.go).
// Portiert in W5 des Plans docs/plan/go-portierung-plan.md.
package search
