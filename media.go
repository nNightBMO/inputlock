package main

import (
	"strings"
	"time"
)

// Медиа: пауза при включении блокировки и возобновление при разблокировке.
//
// Работает через MPRIS (D-Bus): так отзываются плееры, браузеры (YouTube и др.),
// Spotify, VLC и т.д. Плеер без MPRIS (например, mpv без скрипта mpv-mpris)
// на паузу не встанет.
//
// Ставятся на паузу только те плееры, которые в этот момент ИГРАЛИ, и после
// разблокировки запускаются обратно именно они. Плеер, который уже стоял на паузе,
// мы не трогаем и не запускаем.
//
// Используется busctl из systemd: отдельных пакетов (playerctl) не нужно.

const (
	mprisPrefix = "org.mpris.MediaPlayer2."
	mprisPath   = "/org/mpris/MediaPlayer2"
	mprisPlayer = "org.mpris.MediaPlayer2.Player"
	mediaCmdTTL = 3 * time.Second
)

// parseMPRISNames достаёт имена MPRIS-плееров из вывода `busctl --user list --no-legend`.
func parseMPRISNames(out string) []string {
	var names []string
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) > 0 && strings.HasPrefix(f[0], mprisPrefix) {
			names = append(names, f[0])
		}
	}
	return names
}

// parsePlaybackStatus разбирает вывод `busctl get-property ... PlaybackStatus`,
// вида `s "Playing"`. Пустая строка, если формат неожиданный.
func parsePlaybackStatus(out string) string {
	f := strings.Fields(out)
	if len(f) < 2 || f[0] != "s" {
		return ""
	}
	return strings.Trim(f[1], `"`)
}

// pauseMedia ставит на паузу все играющие MPRIS-плееры и возвращает их имена,
// чтобы resumeMedia запустил обратно именно их.
func pauseMedia() []string {
	out, err := runCmd(mediaCmdTTL, "busctl", "--user", "list", "--no-legend")
	if err != nil {
		logf("пауза медиа недоступна (busctl): %v", err)
		return nil
	}
	var paused []string
	for _, name := range parseMPRISNames(string(out)) {
		st, err := runCmd(mediaCmdTTL, "busctl", "--user", "get-property", name,
			mprisPath, mprisPlayer, "PlaybackStatus")
		if err != nil || parsePlaybackStatus(string(st)) != "Playing" {
			continue
		}
		if _, err := runCmd(mediaCmdTTL, "busctl", "--user", "call", name,
			mprisPath, mprisPlayer, "Pause"); err != nil {
			logf("не удалось поставить на паузу %s: %v", name, err)
			continue
		}
		paused = append(paused, name)
	}
	logf("на паузу поставлено плееров: %d %v", len(paused), paused)
	return paused
}

// resumeMedia запускает обратно плееры, которые поставил на паузу pauseMedia.
func resumeMedia(names []string) {
	n := 0
	for _, name := range names {
		if _, err := runCmd(mediaCmdTTL, "busctl", "--user", "call", name,
			mprisPath, mprisPlayer, "Play"); err != nil {
			logf("не удалось возобновить %s: %v (плеер мог закрыться)", name, err)
			continue
		}
		n++
	}
	if len(names) > 0 {
		logf("возобновлено плееров: %d из %d", n, len(names))
	}
}
