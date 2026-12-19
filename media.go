package main

import (
	"strings"
	"time"
)

// pauseMedia ставит на паузу MPRIS-плееры, которые сейчас играют, и возвращает
// список тех, кого поставили на паузу именно мы. Плееры, уже стоявшие на паузе,
// не трогаем и при разблокировке не запускаем.
//
// Работает через D-Bus (busctl из systemd), без playerctl: MPRIS-свойство
// PlaybackStatus и методы Pause/Play. Плеер без MPRIS (например, mpv без
// mpv-mpris) не увидим.
func pauseMedia() []string {
	const t = 3 * time.Second

	out, err := runCmd(t, "busctl", "--user", "list", "--no-legend")
	if err != nil {
		logf("пауза медиа недоступна: busctl list: %v", err)
		return nil
	}
	players := parseMPRISPlayers(out)
	var paused []string
	for _, name := range players {
		status, err := runCmd(t, "busctl", "--user", "get-property", name,
			"/org/mpris/MediaPlayer2", "org.mpris.MediaPlayer2.Player", "PlaybackStatus")
		if err != nil {
			logf("медиа: %s: PlaybackStatus: %v", name, err)
			continue
		}
		if parseMPRISString(status) != "Playing" {
			continue
		}
		if _, err := runCmd(t, "busctl", "--user", "call", name,
			"/org/mpris/MediaPlayer2", "org.mpris.MediaPlayer2.Player", "Pause"); err != nil {
			logf("медиа: %s: Pause: %v", name, err)
			continue
		}
		paused = append(paused, name)
	}
	if len(players) > 0 {
		logf("медиа на паузе: %d из %d MPRIS-плееров (busctl)", len(paused), len(players))
	}
	return paused
}

// resumeMedia запускает обратно ровно те плееры, которые pauseMedia поставил
// на паузу. Закрытый за время блокировки плеер просто не ответит — это нормально.
func resumeMedia(paused []string) {
	const t = 3 * time.Second

	n := 0
	for _, name := range paused {
		if _, err := runCmd(t, "busctl", "--user", "call", name,
			"/org/mpris/MediaPlayer2", "org.mpris.MediaPlayer2.Player", "Play"); err != nil {
			logf("медиа: %s: Play: %v", name, err)
			continue
		}
		n++
	}
	if len(paused) > 0 {
		logf("медиа возобновлено: %d из %d плееров (busctl)", n, len(paused))
	}
}

// parseMPRISPlayers достаёт имена активных MPRIS-плееров из `busctl --user list
// --no-legend`. Активируемые, но не запущенные сервисы (PID «-», например
// playerctld) пропускаем, чтобы не запускать их запросами.
func parseMPRISPlayers(out []byte) []string {
	var names []string
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) < 2 || !strings.HasPrefix(f[0], "org.mpris.MediaPlayer2.") || f[1] == "-" {
			continue
		}
		names = append(names, f[0])
	}
	return names
}

// parseMPRISString разбирает строковый ответ `busctl get-property` вида `s "Playing"`.
func parseMPRISString(out []byte) string {
	s := strings.TrimSpace(string(out))
	if strings.HasPrefix(s, "s ") {
		s = strings.TrimSpace(s[2:])
	}
	return strings.Trim(s, `"`)
}
