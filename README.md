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
- **Media pause.** On lock, all MPRIS players (browsers, Spotify, VLC, ...) are paused. It uses `playerctl` if present and falls back to `busctl`. Playback is not resumed on unlock.
- **Microphone mute (optional, removable).** The default microphone source is muted on lock and restored on unlock. It can be disabled at runtime, or compiled out completely.
- **Scriptable and voice-friendly.** Idempotent `lock` / `unlock` / `status` commands let a script or voice assistant control it safely.
- **Safe by default.** Refuses to start without access to `/dev/input` instead of silently doing nothing, and every external command has a timeout.

## Requirements

- Linux with evdev (`/dev/input/event*`)
- Go 1.21+ to build
- Membership in the `input` group to read and grab input devices
- Optional: `playerctl` (media pause; `busctl` from systemd is the fallback), `wpctl` from PipeWire/WirePlumber (microphone mute), `systemd` (inhibitors), `notify-send` (error notification when started from a keybind)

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

On Arch: `sudo pacman -S go playerctl`.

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
| `--no-mic` | off | Do not mute the microphone. |
| `--no-media` | off | Do not pause media. |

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

A microphone is not an evdev input device, so grabbing does not affect it. By default it is muted separately through `wpctl` (the default audio source) and restored on unlock. If it was already muted before the lock, it is left that way. To keep the microphone live (for example, so a voice assistant can call `inputlock unlock`):

1. Run with `--no-mic`, or
2. Build with `-tags nomic` (the mute code is not compiled in), or
3. Comment out the `muted = micMute()` line in `main.go`.

The microphone code lives in `mic.go`, with no-op stubs in `mic_off.go`. Be aware that while the mic is live, anyone nearby can talk to the assistant.

## Limitations and security notes

- This is a deterrent against someone casually touching your machine, **not a security boundary**. Someone with physical access can still hard power-off, boot another OS, or plug in a display and read what is on screen. Use a real screen locker for that.
- Joining the `input` group lets any program running as you read all keyboard input. Weigh that, or run the binary with narrower privileges.
- Exempting virtual devices means any local process allowed to create uinput devices can still inject input.
- A device already grabbed by another program cannot be grabbed (it is skipped and logged).
- Only MPRIS players can be paused. Players without MPRIS (for example mpv without `mpv-mpris`) are not.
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
| `media.go` | Media pause via MPRIS |
| `mic.go` | Microphone mute (default build) |
| `mic_off.go` | No-op stubs (`-tags nomic`) |
| `main_test.go` | Combination parsing, ioctl numbers, virtual-device policy |
