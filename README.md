# inputlock

**A silent input lock for Linux. The machine looks frozen to anyone who touches it, while your background jobs keep running.**

Leave your laptop on with an agent or a long task running, walk away, and nobody can touch anything. Keyboards, mice, touchpads, touchscreens and power/lid buttons all go dead, the screen keeps showing whatever it showed, and only your secret key combination brings everything back.

It is a single static Go binary with no dependencies beyond the standard library. It was built for Arch Linux + Hyprland, but it works at the kernel input level (evdev), so it is compositor-independent (Hyprland, Sway, GNOME, KDE, X11, even a bare TTY).

## How it works

- Takes an exclusive grab (`EVIOCGRAB`) on every physical `/dev/input/event*` device. The compositor and every other program stop receiving events from them.
- Reads the raw events itself and waits for the unlock combination. When it is pressed and all keys are released, the grab is dropped and nothing is left stuck.
- Rescans every 250 ms, so a keyboard or mouse plugged in *while locked* is grabbed too.
- Runs under `systemd-inhibit`, so idle, sleep, suspend, the power button and the lid switch do nothing while locked. If `systemd-inhibit` is unavailable it falls back to running directly.
- If the process dies for any reason, the kernel releases the grab and input comes back. It cannot get stuck locked by a crash.

## Features

- **Silent.** No lock screen, no visual change.
- **Virtual input exceptions.** Devices created through uinput (ydotool, etc.) are *not* grabbed by default, so agents that type or click through virtual devices keep working. Configurable (see below).
- **Media pause and resume.** On lock, every MPRIS player that is currently *playing* (browsers, Spotify, VLC, ...) is paused. On unlock, exactly those players are resumed. Players that were already paused are left alone.
- **Microphone mute (on by default).** The recording streams of applications are muted on lock and restored on unlock, without touching the microphone device itself. Disable it with `--no-mic`, or compile it out completely. See the Microphone section.
- **Scriptable and voice-friendly.** Idempotent `lock` / `unlock` / `status` commands let a script or voice assistant control it safely.
- **Safe by default.** Refuses to start without access to `/dev/input` instead of silently doing nothing, and every external command has a timeout.

## Requirements

- Linux with evdev (`/dev/input/event*`)
- Go 1.21+ to build
- Membership in the `input` group to read and grab input devices
- Optional: `busctl` from systemd (media pause/resume; present on any systemd system), `pw-dump` and `wpctl` from PipeWire/WirePlumber (microphone mute; skipped with `--no-mic`), `systemd-inhibit` (inhibitors), `notify-send` (error notification when started from a keybind)

## Build and install

```bash
CGO_ENABLED=0 go build -ldflags="-s -w" -o inputlock .
install -Dm755 inputlock ~/.local/bin/inputlock

sudo usermod -aG input "$USER"   # one time, then log out and back in
```

Build **without** microphone muting:

```bash
CGO_ENABLED=0 go build -tags nomic -ldflags="-s -w" -o inputlock .
```

On Arch: `sudo pacman -S go`.

## Usage

```
inputlock toggle    # lock, or unlock if already locked
inputlock lock      # lock (no-op if already locked)
inputlock unlock    # unlock (no-op if already unlocked)
inputlock status    # prints locked/unlocked; exit code 0 if locked
inputlock test      # like toggle, but auto-unlocks after 30 seconds
```

| Flag | Default | Meaning |
|---|---|---|
| `--combo` | `META+ALT+L` | Unlock combination. Modifiers: `META`/`SUPER`, `ALT`, `CTRL`, `SHIFT`; keys: letters, digits, `F1`-`F12`, `ESC`, `SPACE`, arrows, etc. |
| `--timeout SEC` | `0` | Auto-unlock after N seconds (0 = never). Useful as a safety net. |
| `--exempt-virtual` | `all` | Which uinput devices are *not* grabbed: `all`, `none`, or a comma-separated list of name substrings. |
| `--grab-virtual` | none | Virtual devices to grab anyway (name substrings). Needed for remappers like keyd/kanata/xremap. |
| `--no-mic` | off | Do not mute the microphone (see Microphone). |
| `--no-media` | off | Do not touch media at all (no pause, no resume). |
| `--no-resume` | off | Pause media on lock but do not resume it on unlock. |
| `--mute-mic` | - | Deprecated no-op (muting is the default), kept so old keybinds keep working. |

The unlock combination is matched against **physical key positions** (evdev codes), so it works regardless of keyboard layout. Left and right modifiers are interchangeable. Logs go to `$XDG_RUNTIME_DIR/inputlock.log`.

**Test first.** Run `inputlock test` and confirm that (1) nothing responds, (2) your combination unlocks, and (3) auto-unlock fires if it does not. Do not leave the machine until you have seen the whole cycle work.

## Hyprland

The same combination locks and unlocks. While locked, Hyprland receives no input, so the unlock is handled by `inputlock` itself.

Hyprland 0.55+ (Lua config):

```lua
hl.bind("SUPER + ALT + code:46", hl.dsp.exec_cmd("~/.local/bin/inputlock toggle"))
```

Older hyprlang config:

```ini
bind = SUPER ALT, code:46, exec, ~/.local/bin/inputlock toggle
```

`code:46` is the `L` key: Hyprland uses xkb keycodes, which are evdev codes + 8 (`L` is evdev 38). Binding by code keeps it working on any keyboard layout. Use `wev` to find other codes.

## Virtual input and agents

Hardware input is grabbed. **Virtual** input created via uinput (for example `ydotool`) is left alone by default, so an agent can keep typing and clicking while the physical devices are dead. Virtual devices are identified by their sysfs location (`/sys/devices/virtual/input/`). Bluetooth HID devices (which live under `.../virtual/misc/uhid/`) count as physical and are grabbed.

Things that never go through evdev are unaffected by the lock and keep working: the Wayland virtual-keyboard protocol (`wtype`, `wlrctl`), compositor IPC (`hyprctl`), and browser automation.

**Remappers (keyd, kanata, xremap).** These grab your physical keyboard themselves and emit through a virtual device. If that virtual device is exempt, the lock leaks. Lock their output explicitly:

```bash
inputlock toggle --grab-virtual keyd,kanata
```

Note that the unlock combination must then be typed in the remapped keys.

## Microphone

A microphone is not an evdev input device, so grabbing does not affect it. `inputlock` mutes recording streams separately; this is on by default and can be turned off with `--no-mic`.

The mute is on by default and can be turned off with `--no-mic`. It is done in software, per application: every PipeWire recording stream (`Stream/Input/Audio`) is muted with `wpctl`, and unmuted again on unlock. The microphone device itself, and its firmware, are never touched. New streams that appear while locked are picked up within about 2 seconds. Streams that were already muted before the lock are left alone.

**Why not mute the device?** Muting the default source (`wpctl set-mute @DEFAULT_AUDIO_SOURCE@`) goes through the ALSA hardware mixer by default. WirePlumber documents this: `api.alsa.soft-mixer = true` is what "will disable the hardware mixer for volume control and mute". On a USB microphone whose firmware manages its own mute and headphone monitoring, writing to the hardware mixer broke the monitoring until the device was replugged. The earlier versions of this tool did exactly that. If you mute your microphone by hand elsewhere and see similar problems, setting `api.alsa.soft-mixer = true` for that device in a WirePlumber rule is the documented way to keep mute in software.

Limits of the stream-level mute: applications that read the microphone directly through ALSA, bypassing PipeWire, are not muted, and a stream that starts during the lock can hear the microphone for up to 2 seconds. It needs `pw-dump` and `wpctl`; if they are missing, nothing is muted and the reason is logged.

Running with `--no-mic` leaves the microphone live, which lets a voice assistant call `inputlock unlock`. While the microphone is live, anyone nearby can talk to the assistant too.

To remove the mute code entirely, build with `-tags nomic` (the code is not compiled in, and the mute never happens), or comment out the `restoreMic = micMute()` line in `main.go`. The microphone code lives in `mic.go`, with no-op stubs in `mic_off.go`.

## Limitations and security notes

- This is a deterrent against someone casually touching your machine, **not a security boundary**. Someone with physical access can still hard power-off, boot another OS, or plug in a display and read what is on screen. Use a real screen locker for that.
- Joining the `input` group lets any program running as you read all keyboard input. Weigh that, or run the binary with narrower privileges.
- Exempting virtual devices means any local process allowed to create uinput devices can still inject input.
- A device already grabbed by another program cannot be grabbed (it is skipped and logged).
- Only MPRIS players can be paused and resumed. Players without MPRIS (for example mpv without `mpv-mpris`) are not. A player closed during the lock cannot be resumed.
- The screen stays on and visible. Blanking it is up to your idle daemon (`hypridle`, ...).
- Tested on real hardware (Arch Linux, Hyprland). Confirmed: grabbed physical input devices do not respond; the unlock combination unlocks before the 30-second `inputlock test` timeout; a USB input device plugged in while locked is grabbed too; MPRIS media is paused on lock.

## Development

```bash
gofmt -l .                 # should print nothing
go vet ./... && go vet -tags nomic ./...
go test ./... && go test -tags nomic ./...
```

Layout:

| File | Purpose |
|---|---|
| `main.go` | Core: device grab, unlock combination, daemon, commands |
| `media.go` | Media pause and resume via MPRIS (busctl) |
| `mic.go` | Optional stream-level microphone mute (default build) |
| `mic_test.go` | `pw-dump` parsing test (default build) |
| `mic_off.go` | No-op stubs (`-tags nomic`) |
| `main_test.go` | Combination parsing, ioctl numbers, virtual-device policy, MPRIS parsing, daemon flags |
