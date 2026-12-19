//go:build nomic

package main

// Сборка БЕЗ мюта микрофона: go build -tags nomic -o inputlock .
//
// МИКРОФОН: в этой сборке он никогда не глушится, и вызовы из main.go
// превращаются в пустышки. Подробности и причины: см. mic.go.

// micMuteBuilt: false, мют микрофона в этот бинарник не вкомпилирован.
const micMuteBuilt = false

// micMute ничего не делает и возвращает nil (восстанавливать нечего).
func micMute() (restore func()) { return nil }
