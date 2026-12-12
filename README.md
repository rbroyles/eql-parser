# EQ Legends DPS Dashboard

A Go-based application that parses EverQuest Legends log files in real-time to provide a live DPS (Damage Per Second) dashboard.

## Project Overview

The application works by tailing a log file, parsing each line to identify combat events (damage, healing, resists, etc.), and maintaining an internal state of the encounter. This state is then served via a web interface (using SSE for live updates and a REST API for control).

## Core Components

- `parser.go`: Contains the logic for parsing raw log lines into structured `CombatEvent` objects.
- `state.go`: Manages the state of the current encounter, including damage statistics for various targets and benchmark data.
- `server.go`: Handles the HTTP server, including the SSE endpoint for streaming snapshots, the REST API for interaction, and static file serving.
- `main.go`: The entry point that wires everything together, parses flags, and starts the log tailer and HTTP server.

## Data Models

Key models for AI reference:

- `CombatEvent`: Represents a single action in a combat log.
    - `Source`: Who performed the action.
    - `Target`: Who was affected.
    - `Amount`: The numerical value of the action (damage/heal).
    - `DamageType`: Category of the action (Melee, Spell, DoT, Pet, Healing, Incoming, Resist, Proc, Critical, Charm).
    - `SubType`: Specific variant of the damage type.

- `StateSnapshot`: The structure of the data sent to the web frontend.
- `TargetData`: Keeps track of individual damage dealt to a specific target.

## AI Contribution Guide

To make it easy for an AI to contribute:

1. **Parsing Logic**: Most changes related to new combat mechanics or log formats should be made in `parser.go` within `ParseCombatMessage`.
2. **State Management**: Changes to how statistics are calculated or stored should be made in `state.go`.
3. **API/Web**: Changes to the web interface or API endpoints are in `server.go`.
4. **Testing**: Run tests using `go test ./...` to ensure no regressions occur. The project uses `sample_log.txt` for testing.

## Compilation and Execution

### Prerequisites
- Go 1.26.8 or later.

### Compilation
To compile the application:
```bash
go build -o eql-dps .
```

### Running the Application
You can run the application by specifying the required flags:
```bash
./eql-dps -log <path_to_log_file> -char <character_name> -pet <pet_name> -port <port> -idle-timeout <seconds>
```

**Example:**
```bash
./eql-dps -log sample_log.txt -char Ichur -pet "A fire giant wizard pet" -port 8080 -idle-timeout 7
```

**Flags:**
- `-log`: Path to the EverQuest log file (default: `sample_log.txt`).
- `-char`: Name of your character (defaults to filename if not provided).
- `-pet`: Name of your active pet (optional).
- `-port`: HTTP server port (default: 8080).
- `-idle-timeout`: Seconds of combat inactivity before the "auto" mode considers the encounter finished.

### Benchmarks
The application stores benchmarks in `benchmarks.json`. These are automatically loaded on startup and can be managed via the `/api/benchmarks` endpoint.
