# EQ Legends DPS Dashboard

A Go-based application that parses EverQuest Legends log files in real-time to provide a live DPS (Damage Per Second) dashboard.

## Project Overview

The application works by tailing a log file, parsing each line to identify combat events (damage, healing, resists, etc.), and maintaining an internal state of the encounter. This state is then served via a web interface (using SSE for live updates and a REST API for control).

## Core Components

- `parser.go`: Turns raw log lines into structured `CombatEvent` objects.
- `state.go`: The running state: totals, targets, party, pets, charm, time ranges, and reading/following the log file.
- `encounters.go`: Splits combat into encounters (fights) and serves the searchable encounter list.
- `insights.go`: Deaths and death recaps, play sessions and experience per zone, and personal bests.
- `loadouts.go`: Saved loadouts (classes, weapon, level, notes) and which fights they're tagged on.
- `server.go`: HTTP server: live updates (SSE), the control API, the file browser, and the web page.
- `security.go`: Only accepts requests from this computer, and not from other websites.
- `appdirs.go`: The settings folder, and opening the browser on start.
- `main.go`: Entry point: flags, startup, and the HTTP server.
- `web/index.html`: The dashboard (built into the program).

## Data Models

Key models for AI reference:

- `CombatEvent`: Represents a single action in a combat log.
    - `Source`: Who performed the action.
    - `Target`: Who was affected.
    - `Amount`: The numerical value of the action (damage/heal).
    - `DamageType`: Category of the action (Melee, Spell, DoT, Pet, Healing, Incoming, Resist, Charm). Weapon procs arrive as Spell and are turned into Melee with a `Proc: <name>` sub-type.
    - `SubType`: Specific variant of the damage type.

- `StateSnapshot`: The structure of the data sent to the web frontend.
- `TargetData`: Keeps track of individual damage dealt to a specific target.

## AI Contribution Guide

To make it easy for an AI to contribute:

1. **Parsing Logic**: Most changes related to new combat mechanics or log formats should be made in `parser.go` within `ParseCombatMessage`.
2. **State Management**: Changes to how statistics are calculated or stored should be made in `state.go`.
3. **API/Web**: Changes to the web interface or API endpoints are in `server.go`.
4. **Testing**: Run tests using `go test ./...` to ensure no regressions occur. Test logs are in `testFiles/`.

## Compilation and Execution

### Prerequisites
- Go 1.26.8 or later (only to build it; players just need the program).

### Building
```bash
go build -o eql-dps .                                        # for this computer
GOOS=windows GOARCH=amd64 go build -o dist/eql-dps.exe .     # for Windows
GOOS=linux   GOARCH=amd64 go build -o dist/eql-dps .         # for Linux
```
The web page is built into the program, so the single file is all anyone needs. `README-players.txt` is the guide to hand out with it.

### Running
```bash
./eql-dps
```
It opens the dashboard in your browser (http://localhost:8085). Choose your log file with **Browse…**; the last file is reopened next time. The character name comes from the file name (`eqlog_Ichur_neriak.txt` → Ichur).

**Flags (all optional):**
- `-log`: Log file to open, instead of the last one used.
- `-char`: Character name, if it can't be read from the file name.
- `-port`: Port for the dashboard (default 8085).
- `-host`: Address to listen on (default 127.0.0.1, this computer only; 0.0.0.0 allows other machines on your network).
- `-idle-timeout`: Seconds without combat that end an encounter (default 7; can also be set in the dashboard).
- `-no-browser`: Don't open the browser on start.
- `-data-dir`: Folder for settings, instead of the default below.

### Settings
Settings are kept in your user settings folder, so they're found wherever the program is started from:

- Windows: `%AppData%\eql-dps` (`C:\Users\<name>\AppData\Roaming\eql-dps`)
- Linux: `~/.config/eql-dps`
- macOS: `~/Library/Application Support/eql-dps`

| File | What's in it |
|---|---|
| `config.json` | Last log file, character name, encounter split time |
| `enemies.json` | Names marked as enemies with 🎯 |
| `loadouts.json` | Loadouts, when each was used, and per-fight tags. **Can't be rebuilt from the log: back it up.** |

Everything else (encounters, deaths, sessions, bests, targets) is worked out from the log each time it's read. Settings from older versions, kept in the folder the program was started from, are copied over on first start.

### Testing
```bash
go test ./...
```
Tests use the files in `testFiles/`.
