# Loupedeck Commander (Go)

**Loupedeck Commander** (`loupedeck-commander`) is a standalone, zero-CGO Go hardware daemon, interactive Web Emulator & Configuration Studio, and configuration validator for Loupedeck and Razer Stream Controller devices.

---

## Features

- **Hardware Daemon (`run`)**: Direct serial/WebSocket-framed communication with physical Loupedeck & Razer consoles, including automatic USB discovery, hotplug reconnect, RGB565 screen rendering, haptic feedback, and physical button/knob handling.
- **Interactive Web Emulator & Configuration Studio (`emulate`)**: Built-in HTTP/SSE web server with an embedded UI (`pkg/emulator/emulator-ui.html`) for visual profile editing, live or dry-run button/knob/touch testing, OPC UA node simulation, and YAML/JSON export.
- **Hybrid Mode (`hybrid` / `both`)**: Runs physical hardware and the Web Emulator simultaneously, keeping screens, button LEDs, brightness, haptics, and inputs synchronized in real time (with automatic USB hotplug reconnect while the emulator remains active).
- **Configuration Validator & Auto-Fix (`validate`)**: Validates application configs and profile files for schema issues, missing references, and deprecated attributes (`--fix` automatically upgrades legacy profile syntax).
- **Multi-Protocol Interfaces**:
  - **OPC UA** (`github.com/gopcua/opcua`): Monitored item subscriptions, session reuse across profile switches, and read/write calls.
  - **HTTP**: REST/HTTP requests with template interpolation.
  - **Shell**: Sanitized command execution with dry-run simulation support.
- **100% Offline Reproducible Builds**: All Go dependencies are vendored under `./vendor` (`GOPROXY=off`, `GOSUMDB=off`, `CGO_ENABLED=0`).
- **CMake + CMakePresets + Git-Tag Versioning**: Full CMake build, test (`CTest`), and package (`CPack` `.deb`, `.tar.gz`, `.zip`) pipeline driven by `CMakePresets.json` and Git tags.

### Supported Devices

| Model ID  | Device Name               | Grid (`Cols x Rows`) | Side Strips  |
| :-------- | :------------------------ | :------------------: | :----------: |
| `live`    | Loupedeck Live            |       `4 x 3`        | Left & Right |
| `ct`      | Loupedeck CT              |       `4 x 3`        | Left & Right |
| `live-s`  | Loupedeck Live S          |       `5 x 3`        |      —       |
| `razer`   | Razer Stream Controller   |       `4 x 3`        | Left & Right |
| `razer-x` | Razer Stream Controller X |       `5 x 3`        |      —       |

---

## Project Structure

```text
.
├── CMakeLists.txt              # CMake build, CTest, and CPack configuration
├── CMakePresets.json           # Configure, Build, Test, Package, and Workflow presets
├── Makefile                    # Convenience wrapper around CMake presets & Go toolchain
├── build.sh                    # One-step configure + build + CPack script
├── cmake/
│   └── GitVersion.cmake        # Git-tag based version resolver (git describe)
├── cmd/
│   └── loupedeck-commander/    # CLI entrypoint (main.go, main_test.go)
├── config/
│   ├── config.yaml             # Default SmartHome Hub application configuration
│   ├── profile-lights.yaml     # Example profile 1: Smart Home Lighting & Scenes
│   └── profile-sockets.yaml    # Example profile 2: Smart Power Sockets & Energy
├── data/
│   └── icons/                  # 90x90 button icons & 60x270 side-strip PNG graphics
├── doc/
│   └── img/                    # Documentation & sample layout screenshots
├── pkg/
│   ├── commander/              # BaseLoupeDeckHandler, ButtonField, and Button state machine
│   ├── config/                 # Application/Profile config loader, validator & auto-fixer
│   ├── device/                 # Hardware serial protocol, RGB565 2D canvas & emulated device
│   ├── emulator/               # HTTP/SSE Web Emulator & Configuration Studio server
│   └── interfaces/             # OPC UA, HTTP, and Shell interface managers
└── vendor/                     # Vendored Go module dependencies for offline builds
```

---

## CLI Usage

```bash
loupedeck-commander [config-file] [options]
loupedeck-commander [command] [config-file] [options]
loupedeck-emulator [config-file] [options]  # Direct shortcut for 'loupedeck-commander emulate'
```

### Commands

| Command    | Description                                                                              |
| :--------- | :--------------------------------------------------------------------------------------- |
| `run`      | Start the Loupedeck Commander hardware daemon *(default)*                                |
| `emulate`  | Start the interactive Web Emulator & Configuration Studio                                |
| `hybrid`   | Start physical hardware & Web Emulator simultaneously (alias: `both`, defaults to live)  |
| `panel`    | Start the Web Emulator in **Live Mode** showing only the device console (no Studio UI)   |
| `validate` | Validate configuration and profile files for errors and deprecations                     |
| `version`  | Print version, Git tag/commit, Go toolchain, and build timestamp                         |
| `help`     | Show CLI usage and options                                                               |

### Options

| Option                  | Description                                                                                 |
| :---------------------- | :------------------------------------------------------------------------------------------ |
| `--config=<file>`, `-c` | Application config file (default: `config/config.yaml` or `config/config-<hostname>.yaml`)  |
| `--host=<hostname>`     | Resolve `config/config-<hostname>.yaml`                                                     |
| `--bind=<addr>`, `-b`   | Bind IP/address for the Web Emulator (default: `0.0.0.0` for LAN/network access; use `127.0.0.1` for local-only) |
| `--port=<number>`, `-p` | HTTP port (or `host:port`) for the Web Emulator (default: `3080`)                           |
| `--hybrid`, `--both`    | Run physical hardware & Web Emulator simultaneously (defaults to live execution mode)       |
| `--live`                | Execute real Shell/HTTP/OPC UA calls in emulator/hybrid mode (default in `hybrid`/`panel`)  |
| `--dry-run`             | Simulate Shell/HTTP/OPC UA calls instead of executing them (useful with `hybrid --dry-run`) |
| `--device-only`         | Show only the Loupedeck device in the web UI (hide Studio, config editor & log panels)      |
| `--model=<model>`       | Emulated device model: `live` \| `ct` \| `live-s` \| `razer` \| `razer-x` (default: `live`) |
| `--fix`                 | Automatically fix deprecated button attributes & typos during `validate`                    |
| `--version`, `-v`       | Print version information and exit                                                          |
| `--help`, `-h`          | Show help message and exit                                                                  |

### Examples

```bash
# Start hardware daemon using the default SmartHome config (config/config.yaml)
./loupedeck-commander

# Or pass a specific config file directly (defaults to 'run' mode)
./loupedeck-commander config/config.yaml

# Launch Web Emulator & Configuration Studio directly via the one-call shortcut
# Listens on 0.0.0.0:3080 by default (accessible locally via http://localhost:3080
# and from other devices on the network via http://<host-ip>:3080)
./loupedeck-emulator

# Or with custom config & options on port 3080 (safe dry-run mode), or restricted to localhost
./loupedeck-emulator config/config.yaml --port=3080
./loupedeck-emulator --bind=127.0.0.1 --port=3080

# Launch Hybrid Mode (physical hardware + Web Emulator Studio synchronized, live mode)
./loupedeck-commander hybrid config/config.yaml
# (or: ./loupedeck-commander both --device-only, or safely test with: ./loupedeck-commander hybrid --dry-run)

# Launch Web Emulator in Live Mode showing ONLY the virtual device console (no Studio UI)
./loupedeck-commander panel config/config.yaml
# (or: ./loupedeck-emulator --live --device-only)

# Validate configuration and auto-fix deprecated profile attributes
./loupedeck-commander validate config/config.yaml --fix

# Print build & Git-tag version metadata
./loupedeck-commander --version
```

### Example Configuration (`config/`)

The repository includes a ready-to-run Smart Home configuration in [`config/config.yaml`](config/config.yaml) with two profiles (switched via physical buttons `1` and `2`):

![Sample Smart Home Layout](doc/img/sample-layout.png)

- **[`config/profile-lights.yaml`](config/profile-lights.yaml) (`lights`)**: Controls room lighting (`Living Room`, `Kitchen`, `Bedroom`, `Office`, `Hallway`, `Bathroom`, `Garden`, `Garage`), lighting scenes (`Movie Scene`, `Reading`, `Party Mode`), a 1s delayed-hold `ALL OFF` master button, `AUTO LUX` daylight toggle on the right touch strip, and 6 rotary dimmers (`knobTL`..`knobBR`).
- **[`config/profile-sockets.yaml`](config/profile-sockets.yaml) (`sockets`)**: Controls smart power outlets (`Coffee Maker`, `Desk PC`, `3D Printer`, `Home NAS`, `TV & Audio`, `Dishwasher`, `Washer`, `EV Wallbox`, `Heat Pump`, `Garden Pump`, `PV Priority`), a 1.5s delayed-hold `Kill Standby` button, `ECO MODE` load-shedding toggle, and rotary controls for EV charge current, heat pump target temperature, and ventilation speed.

### Rotary Knobs Usage & Behavior

Rotary knobs (`knobTL`, `knobCL`, `knobBL`, `knobTR`, `knobCR`, `knobBR`) support both **rotation** and **click** interactions:

- **Immediate transmission on `rotate` and click**: Turning a knob immediately executes its configured actions (`opcua`, `http`, `cmd`, etc.) with the updated `{value}` on every rotation step, in addition to transmitting on knob click. Profile-level click filters (`parameters.filter: pressed` or `released`) prevent double-firing on clicks without blocking `rotated` events.
- **Stale OPC UA echo suppression**: While a knob is actively being turned, incoming `nodeid` subscription echoes that lag behind the local target value are suppressed for a short grace window so rapid rotary adjustments remain smooth and never jump backward.
- **Clamped value range (`0` to `100` by default)**:
  - Rotating **clockwise** increases `{value}` and clamps at `max` (default: `100`).
  - Rotating **counter-clockwise** decreases `{value}` and clamps at `min` (default: `0`).
  - Values stop at the configured bounds instead of wrapping around. The default initial value is `50` and can be customized per knob via `params`:

```yaml
knobs:
  knobTL:
    states:
      "0":
        cmd: 'echo "Living Room Dimmer: {value}%"'
        opcua: ns={namespace};s=Home.Lights.LivingRoom.BrightnessIn
    params:
      min: 0       # Counter-clockwise lower limit (default: 0)
      max: 100     # Clockwise upper limit (default: 100)
      value: 50    # Initial value (default: 50)
      nodeid: ns={namespace};s=Home.Lights.LivingRoom.BrightnessOut
```

### Fill-Level Indicator (Optional Level Bar)

Touchscreen tiles and side-strip displays (`touch.center`, `touch.left`, `touch.right`) support an optional dynamic fill-level bar enabled via `levelBar: true` (default `false`):

- **Rendering Layer Order**:
  1. Background color (`color`)
  2. Fill-level bar (`levelColor`, scaled proportionally to `(value - min) / (max - min)` from `levelDirection`)
  3. Graphic icon (`image`, transparent areas allow the fill bar and background to show through)
  4. Dynamic text overlay (`text` and optional `levelText` supporting `{value}` template substitution)
- **Supported Parameters**:
  - `levelBar`: `true` / `false` (default `false`)
  - `levelColor`: 6-digit hex color `#RRGGBB` (default `"#22c55e"`)
  - `levelDirection`: fill origin — `"bottom"` (default), `"top"`, `"left"`, or `"right"`
  - `levelText`: optional secondary text overlay (e.g. `"{value}%"`), placed opposite `text` when `text` is present
  - `min` / `max` / `value`: numeric bounds and current level (defaults `0`, `100`, `50`)
  - `group`: shared group name (e.g. `"pa-volume"`) to synchronize rotary knob changes directly to matching touch displays locally
  - `nodeid`: OPC UA node ID for live external updates via subscription notifications

```yaml
touch:
  left:
    "0":
      params:
        color: "#1e293b"
        textColor: "#ffffff"
        text: "PA VOL"
        textAlign: center
        textBaseline: top
        levelBar: true
        levelColor: "#22c55e"
        levelDirection: bottom
        levelText: "{value}%"
        min: 0
        max: 100
        value: 50
        nodeid: ns={namespace};s=PA.Master.VolumeOut
      states:
        default: {}
```

### Enhanced Text Formatting (`fontSize`, `fontWeight`, `textRotation`, Outlines, Offsets & Borders)

Touchscreen tiles and side-strip displays (`touch.center`, `touch.left`, `touch.right`) support explicit typography, outline, positioning, and border overrides in `params`, `states.<key>`, or profile `parameters`:

- `font`: CSS-like font string (e.g. `"bold 24px Arial"`)
- `fontSize`: Numeric pixel size override (`> 0` and `<= 200`); takes precedence over the pixel size parsed from `font`
- `fontWeight`: `"normal"` or `"bold"` (case-insensitive); overrides bold detection from `font`
- `textRotation`: Text rotation in degrees — `0` (horizontal, default), `-90` (bottom → top), `90` (top → bottom), `180` (inverted), or `270` (equivalent to `-90`)
- `textAlign`: `"left"`, `"center"`, or `"right"`
- `textBaseline`: `"top"`, `"middle"`, or `"bottom"`
- `textOutlineColor`: Optional `#RRGGBB` stroke/outline color drawn behind glyphs
- `textOutlineWidth`: Optional outline radius in pixels (`0..5`; defaults to `1` when `textOutlineColor` is set and width is `<= 0`)
- `textOffsetX` / `textOffsetY`: Optional numeric pixel offsets added to the computed text anchor `(x, y)`
- `borderColor`: Optional `#RRGGBB` rectangular border color drawn inside the control bounds
- `borderWidth`: Optional border thickness in pixels (`0..10`; defaults to `2` when `borderColor` is set)

Example vertical rotated banner on the `60×270` right side display (`touch.right."0"`):

```yaml
touch:
  right:
    "0":
      params:
        color: "#0f172a"
        textColor: "#f8fafc"
        text: "POWER"
        fontSize: 32
        fontWeight: "bold"
        textRotation: -90
        textAlign: center
        textBaseline: middle
      states:
        default: {}
```

### Independent OPC UA Border & Corner LED Indicators (`borderNodeid` & `indicatorNodeid`)

In addition to a button's primary `nodeid` (which selects the active `states.<key>` entry, background color, and press action), touchscreen buttons can subscribe to **two independent OPC UA nodes** for multi-dimensional status feedback without changing the button's state index:

- **Dynamic Border (`borderNodeid` + `borderColors`)**:
  - `borderNodeid`: OPC UA NodeID (supports `{namespace}` / `{simnbr}` template expansion); automatically subscribed by `OPCUAIf`.
  - `borderColors`: Map of stringified OPC UA values (e.g. `"2"`, `"4"`, `"true"`, `"false"`, and optional `"default"`) to `#RRGGBB` hex colors. Overrides static `borderColor` when a value or `"default"` matches; drawn with `borderWidth` (default `2`).
- **Corner Status LED (`indicatorNodeid` + `indicatorColors`)**:
  - `indicatorNodeid`: Independent OPC UA NodeID; automatically subscribed by `OPCUAIf`.
  - `indicatorColors`: Map of stringified OPC UA values (supports case-insensitive booleans `"true"`/`"1"`, `"false"`/`"0"`, numeric states, and optional `"default"`) to `#RRGGBB` hex colors.
  - `indicatorPosition`: Corner placement — `"top-right"` *(default)*, `"top-left"`, `"bottom-right"`, or `"bottom-left"`.
  - `indicatorRadius`: Circle radius in pixels (default `7`). Rendered with a `2px` `#111111` contrast ring so the LED stays legible on any button background.
- Both live values and resolved colors (`borderColor`, `borderValue`, `indicatorColor`, `indicatorValue`) are also included in the Web Emulator snapshot and validated by `loupedeck-commander validate`.

Example combining primary power state (`nodeid`), hardware power frame (`borderNodeid`), and independent software alive LED (`indicatorNodeid`):

```yaml
touch:
  center:
    "0":
      params:
        text: "A"
        nodeid: ns={namespace};s=Is1.Pwr.compOut.State
        borderNodeid: ns={namespace};s=Is1.Pwr.compOut.InternalState
        borderWidth: 5
        borderColors:
          "2": "#22c55e"
          "1": "#eab308"
          "3": "#dc2626"
          "4": "#555555"
          default: "#222222"
        indicatorNodeid: ns={namespace};s=Is1.ModeCtrl.out.Alive
        indicatorPosition: top-right
        indicatorRadius: 8
        indicatorColors:
          "true": "#00ff88"
          "false": "#dc2626"
          default: "#444444"
      states:
        "0": { color: "#444444", opcua: ns={namespace};s=Is1.Pwr.compIn.PwrOnTrigger, value: true }
        "2": { color: "#11ff11", opcua: ns={namespace};s=Is1.Pwr.compIn.PwrOffTrigger, value: true }
```

---

## Building, Testing & Packaging

### Prerequisites

- **Go** `>= 1.23`
- **CMake** `>= 3.22`
- **Git** (for Git-tag version resolution)
- **Make** or **Ninja**

### Quick Start via `Makefile`

```bash
# Show resolved Git-tag version metadata
make version

# Configure & build default Release binary
make build

# Run unit tests & binary version check via CTest
make test

# Run tests with Go race detector enabled
make test-race

# Cross-compile for Linux (amd64) or Windows (amd64 .exe)
make build-linux
make build-windows

# Generate CPack installers/archives (.deb + .tar.gz)
make package
make package-deb
make package-tgz
make package-windows

# Run full CMake workflow (Configure -> Build -> Test -> CPack)
make workflow

# Clean all build directories and binaries
make clean
```

### Using `CMakePresets.json` Directly

```bash
# List available presets
cmake --list-presets
ctest --list-presets
cpack --list-presets

# Configure, build, test, and package (Release)
cmake --preset release
cmake --build --preset release
ctest --preset release
cpack --preset release

# Or run the complete end-to-end workflow in one command:
cmake --workflow --preset release

# Cross-compile and package for Windows (amd64 .zip):
cmake --workflow --preset windows
```

#### Available Presets

| Preset                | Generator        | Build Dir       | Target OS/Arch       | Packaging (`CPack`)                    |
| :-------------------- | :--------------- | :-------------- | :------------------- | :------------------------------------- |
| `default` / `release` | Unix Makefiles   | `build-RELEASE` | Host (`linux/amd64`) | `DEB`, `TGZ`                           |
| `debug`               | Unix Makefiles   | `build-DEBUG`   | Host                 | `DEB`, `TGZ`                           |
| `race`                | Unix Makefiles   | `build-RACE`    | Host (`-race`)       | —                                      |
| `linux`               | Unix Makefiles   | `build-RELEASE` | `linux/amd64`        | `DEB`, `TGZ`                           |
| `windows`             | Unix Makefiles   | `build-WINDOWS` | `windows/amd64`      | `ZIP`                                  |
| `ninja`               | Ninja            | `build-NINJA`   | Host                 | `DEB`, `TGZ`                           |
| `deb` / `tgz` / `zip` | *(Package-only)* | `build-RELEASE` | Host                 | Single format (`DEB`, `TGZ`, or `ZIP`) |

---

## Git-Tag Versioning Scheme

Version metadata is automatically derived from Git tags by `cmake/GitVersion.cmake` using `git describe --tags --long --dirty --match "v*"` and injected into the Go binary via `-ldflags`:

- **Exact tag (clean working tree)**: `v1.2.3`
- **Exact tag (modified working tree)**: `v1.2.3-dirty`
- **Commits ahead of latest tag**: `v1.2.3-4-g1a2b3c4` (or `v1.2.3-4-g1a2b3c4-dirty`)
- **Untagged repository fallback**: `v0.1.0-0-g<commit>[-dirty]`

CMake writes a `version.stamp` file in the build directory so creating or moving a Git tag automatically triggers relinking of the binary on the next build.

