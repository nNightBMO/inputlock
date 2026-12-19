package main

import (
	"os/exec"
	"strings"
	"time"
)

// pauseMedia ставит на паузу всё медиа при включении блокировки, чтобы не
// выключать музыку и видео вручную.
//
// Работает через MPRIS (D-Bus): так отзываются плееры, браузеры (YouTube и др.),
// Spotify, VLC и т.д. Плеер без MPRIS (например, mpv без скрипта mpv-mpris)
// на паузу не встанет.
//
// Основной путь: playerctl --all-players pause (пакет playerctl).
// Запасной путь без дополнительных пакетов: busctl из systemd.
// Обратно воспроизведение не включается: после разблокировки вы решаете сами.
func pauseMedia() {
	const t = 3 * time.Second

	if p, err := exec.LookPath("playerctl"); err == nil {
		// Код возврата не 0, если плееров нет: это не ошибка.
		if _, err := runCmd(t, p, "--all-players", "pause"); err != nil {
			logf("playerctl pause: %v (возможно, плееров нет)", err)
		} else {
			logf("медиа поставлено на паузу (playerctl)")
		}
		return
	}

	out, err := runCmd(t, "busctl", "--user", "list", "--no-legend")
	if err != nil {
		logf("пауза медиа недоступна: нет playerctl, busctl не сработал: %v", err)
		return
	}
	n := 0
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) == 0 || !strings.HasPrefix(f[0], "org.mpris.MediaPlayer2.") {
			continue
		}
		if _, err := runCmd(t, "busctl", "--user", "call", f[0],
			"/org/mpris/MediaPlayer2", "org.mpris.MediaPlayer2.Player", "Pause"); err == nil {
			n++
		}
	}
	logf("на паузу поставлено плееров: %d (busctl)", n)
}
