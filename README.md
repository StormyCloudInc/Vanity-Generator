# Vanity Domain Generator

A cross-platform desktop application for generating vanity I2P (`.b32.i2p`) and Tor v3 (`.onion`) addresses with custom prefixes. Searches are GPU accelerated: I2P on all platforms, Tor on Windows and Linux.

Instead of accepting a randomly generated address, search for one that starts with a meaningful prefix like `hello`, `stormy`, or `yourhandle`.

<p align="center">
  <img src=".github/images/screenshot-searching.png" alt="Vanity Domain Generator - Searching" width="380">
  &nbsp;&nbsp;
  <img src=".github/images/screenshot-result.png" alt="Vanity Domain Generator - Result" width="380">
</p>

## Features

- **I2P + Tor v3** — generate vanity `.b32.i2p` and `.onion` addresses
- **Prefix, suffix or anywhere** — search for how an address starts, how it ends, or a word in any place
- **GPU acceleration** — Metal (macOS), OpenCL (Windows/Linux) for massively parallel key searching. Tor v3 needs OpenCL
- **Parallel CPU generation** — uses all available CPU cores (~30M keys/sec per core for I2P, ~8M for Tor on an Apple M4)
- **Real-time progress** — live speed, checked count, and estimated time to find a match
- **Headless CLI** — run a search from a terminal without the window, for servers and scripts (see [Headless CLI](#headless-cli))
- **Auto-update** — checks for new releases on GitHub and updates in-place
- **Code signed** — all platform binaries are signed and verifiable
- **Dark mode UI** — clean, modern interface built with [Gio](https://gioui.org)

## Download

Grab the latest release for your platform from [Releases](https://github.com/StormyCloudInc/Vanity-Generator/releases/latest).

| Platform | Architecture | File |
|----------|-------------|------|
| Windows | x86_64 | `vanitygenerator_windows_signed.exe` |
| macOS | Apple Silicon | `vanitygenerator_mac_silicon_signed.dmg` |
| Linux | x86_64 | `vanitygenerator_linux_signed` |

All binaries are code signed:
- **Windows** — Authenticode (right-click → Properties → Digital Signatures)
- **macOS** — Notarized + stapled DMG
- **Linux** — Detached PKCS#7 signature (`.p7s` file)

## Usage

1. Launch the application
2. Select your network — **I2P** or **Tor v3**
3. Choose **Prefix**, **Suffix** or **Contains** (see [Suffixes and words](#suffixes-and-words)), and enter what to look for (valid characters: `a-z`, `2-7`)
4. Adjust the CPU cores slider and enable GPU if available
5. Click **Start search**
6. When a match is found, click **Save keys** to export the private keys — or turn on **Save keys automatically** in the **⋯** menu and every match is saved as soon as it is found

### Where keys are saved

Keys go to the folder shown under **Save keys to** in the **⋯** menu. Click it to choose another folder; **Open keys folder** shows the current one in your file manager.

With **Save keys automatically** on in the same menu, each match goes to that folder the moment it is found, so nothing is lost if a long search is interrupted. You can turn it on during a search; that also saves the matches already on screen. Once the keys are saved, the **Save keys** button becomes **Open keys folder**.

Until you choose one, the folder is:

| Platform | Folder |
|---|---|
| Windows, Linux | The folder the program is in |
| macOS | `Vanity Keys` in your home folder |

On Linux, choosing a folder needs `zenity` or `kdialog` installed.

### I2P

The exported `.dat` file contains your I2P destination and private keys. Keep it safe — anyone with this file can operate the corresponding hidden service.

### Tor v3

Keys are saved as a hidden service directory (`hs_ed25519_secret_key`, `hs_ed25519_public_key`, `hostname`) compatible with Tor's `HiddenServiceDir`.

### How long will it take?

Each additional character in the prefix makes the search 32 times longer. Finding an `n`-character prefix takes `32^n` attempts on average, so the time depends on how many keys per second your hardware checks.

Speeds measured on an Apple M4 (10 cores, built-in GPU):

| Setup | I2P | Tor v3 |
|---|---:|---:|
| 1 CPU core | 30M keys/sec | 7.9M keys/sec |
| 10 CPU cores | 210M keys/sec | 42M keys/sec |
| 10 CPU cores + GPU | 700M keys/sec | CPU only |

Average time to find a match at those speeds:

| Prefix Length | I2P, CPU + GPU | I2P, CPU only | Tor v3 |
|:---:|---|---|---|
| 1–4 | Instant | Instant | Instant |
| 5 | Instant | Instant | ~1 second |
| 6 | ~2 seconds | ~5 seconds | ~25 seconds |
| 7 | ~50 seconds | ~3 minutes | ~14 minutes |
| 8 | ~26 minutes | ~1.5 hours | ~7 hours |
| 9 | ~14 hours | ~2 days | ~10 days |
| 10 | ~19 days | ~2 months | ~10 months |

These are averages, and the search is down to luck: about half of all searches finish in under 70% of the time shown, and about one in seven takes more than twice as long.

Tor v3 is slower because every candidate needs an elliptic-curve operation rather than just a hash. On Windows and Linux a GPU takes on most of that work: an RTX 3080 checks about 700M Tor keys/sec. On macOS, Tor searches run on the CPU only.

The app shows its own estimate under the prefix field. It starts from the figures above, then switches to the speed it measures on your machine once a search has run for a couple of seconds.

### Suffixes and words

**Suffix** looks at the end of the address. Only a few endings exist, because the last characters are mostly fixed:

- **I2P** addresses end in `a` or `q`, so `alpha` is possible and `hello` is not
- **Tor v3** addresses end in `ad`, `id`, `qd` or `yd`, so `squad` is possible and `hello` is not

The app says so if a suffix cannot occur. One that can takes far fewer attempts than a prefix of the same length: 16 times fewer for I2P, 256 times fewer for Tor.

**Contains** finds a word anywhere in the address (for Tor, in the first 48 of its 56 characters). There are more than 40 places it can be in, so it takes about that many times fewer attempts than a prefix.

Both run on the CPU only, and each attempt takes longer than for a prefix. For I2P with a fast graphics card, a prefix can still turn up sooner than the same word anywhere. With all 10 cores of an Apple M4:

| | I2P | Tor v3 |
|---|---:|---:|
| Suffix | 80M keys/sec | 18M keys/sec |
| Contains | 65M keys/sec | 33M keys/sec |

### GPU requirements

The GPU switch only appears for prefixes, and when a compute device is detected at startup. On macOS it only appears for I2P.

- **macOS** — Metal, works out of the box on Apple Silicon.
- **Windows** — OpenCL, provided by the NVIDIA/AMD/Intel graphics driver. No extra setup needed.
- **Linux** — OpenCL, which requires a vendor ICD (driver plugin) that most distros do **not** install by default:
  - **AMD**: `sudo apt install mesa-opencl-icd` (Debian/Ubuntu), or the ROCm OpenCL runtime
  - **NVIDIA**: the proprietary driver's OpenCL package (`nvidia-opencl-icd` on Debian)
  - **Intel**: `intel-opencl-icd`

  Verify detection with `clinfo` (`sudo apt install clinfo`) — if `clinfo` shows no GPU, the app won't either. Launching the app from a terminal prints `[gpu]` diagnostic lines explaining what was (or wasn't) detected.

## Headless CLI

The same program also runs from a terminal without opening its window, for servers, SSH sessions and scripts. It does so whenever it is started with one of the options below.

### 1. Find the program

- **Linux** — the downloaded file is the program. Make it executable once:
  ```bash
  chmod +x vanitygenerator_linux_signed
  ./vanitygenerator_linux_signed -version
  ```
  No display is needed, but the graphics libraries the app is linked with must be installed. `ldd ./vanitygenerator_linux_signed | grep "not found"` lists any that are missing.
- **macOS** — the program is inside the app:
  ```bash
  "/Applications/Vanity Domain Generator.app/Contents/MacOS/vanitygenerator" -version
  ```
- **Windows** — run the `.exe` from Command Prompt with `start /wait`, so that the prompt waits for the search to finish:
  ```bat
  start /wait vanitygenerator_windows_signed.exe -prefix storm
  ```

The examples below call it `vanitygenerator`.

### 2. Run a search

```bash
# I2P address starting with "storm", using every CPU core and the GPU
vanitygenerator -prefix storm

# Whichever of several prefixes turns up first
vanitygenerator -prefix storm,cloud,rain

# Tor v3 address on 4 cores, keys saved in ./keys
vanitygenerator -network torv3 -prefix storm -cores 4 -out keys

# Keep collecting matches until stopped with Ctrl-C
vanitygenerator -prefix storm -endless -out keys

# Tor v3 address ending in "squad", or an I2P address with "storm" anywhere in it
vanitygenerator -network torv3 -suffix squad
vanitygenerator -contains storm

# GPU only, leaving the CPU free
vanitygenerator -prefix storm -cores 0
```

The search stops at the first match unless `-endless` is given. Ctrl-C stops it at any time; keys found up to then are already saved.

### 3. Collect the keys

Every match is saved as soon as it is found, in the directory given with `-out` (the current directory if there is none), and printed as one line with the address, a tab, and the path of its keys:

```
stormq5w…7ltb2u4ohsxy6bq.b32.i2p	keys/stormq5w…7ltb2u4ohsxy6bq.b32.i2p.dat
```

The keys are in the same formats the app saves: a `.dat` file for I2P and a hidden service directory for Tor (see [I2P](#i2p) and [Tor v3](#tor-v3) above). Keep them safe — anyone with these files can operate the corresponding hidden service.

### Options

| Option | Meaning |
|--------|---------|
| `-prefix` | Prefix to search for; several can be given, separated by commas or spaces |
| `-suffix` | Suffix to search for instead; only some are possible (see [Suffixes and words](#suffixes-and-words)) |
| `-contains` | Word to search for anywhere in the address instead |
| `-network` | `i2p` (default) or `torv3` |
| `-cores` | Number of CPU cores to use (default: all); `0` searches on the GPU alone |
| `-gpu` | Use the GPU if there is one that can do the search (default on; `-gpu=false` turns it off) |
| `-gpu-device` | Index of the GPU to use, as `-list-gpus` shows it (default: the first one) |
| `-list-gpus` | List the usable GPUs and exit |
| `-endless` | Keep searching after the first match, until interrupted |
| `-out` | Directory to save the keys in (default: the current directory) |
| `-version` | Print the version and exit |
| `-h` | Show the options |

### Scripts and long searches

Only matches are written to standard output; progress and messages go to standard error. The exit code is 0 after a match, 1 if the search was stopped before one, and 2 for a mistake in the options.

```bash
# Use the address in a script
addr=$(vanitygenerator -prefix storm -out keys | cut -f1)

# Leave a long search running on a server after logging out
nohup vanitygenerator -prefix stormycloud -out keys > found.txt 2> search.log &
tail -f search.log    # speed and progress, one line every 30 seconds
cat found.txt         # the address and key path, once found
```

On a Linux server, `vanitygenerator -list-gpus` shows whether a GPU can be used; if it lists none, see [GPU requirements](#gpu-requirements).

## Build from Source

**Requirements:** Go 1.24+, CGO enabled for GPU support

```bash
# Clone
git clone https://github.com/StormyCloudInc/Vanity-Generator.git
cd Vanity-Generator

# Build (dev version)
go build -o vanitygenerator .
```

### Platform-specific builds

**Windows** (includes GUI subsystem flag and embedded resources):
```bash
go install github.com/tc-hib/go-winres@latest
go-winres make
GOOS=windows GOARCH=amd64 CGO_ENABLED=1 \
  go build -ldflags "-H=windowsgui -s -w" -o vanitygenerator.exe .
```

**Linux** (requires Gio + OpenCL dependencies):
```bash
sudo apt-get install -y gcc pkg-config libwayland-dev libx11-dev \
  libx11-xcb-dev libxkbcommon-x11-dev libgles2-mesa-dev \
  libegl1-mesa-dev libffi-dev libxcursor-dev libvulkan-dev \
  ocl-icd-opencl-dev

GOOS=linux GOARCH=amd64 CGO_ENABLED=1 \
  go build -ldflags "-s -w" -o vanitygenerator .
```

**macOS:**
```bash
GOOS=darwin GOARCH=arm64 CGO_ENABLED=1 \
  go build -ldflags "-s -w" -o vanitygenerator .
```

## How It Works

### I2P

The generator creates I2P destinations using Ed25519 signing keys and checks if the resulting base32 address starts with the target prefix. Each CPU core runs an independent search loop, writing a counter into the signing key padding to produce different destination hashes without regenerating the key pair each time. The counter sits near the end of the destination, so the SHA-256 state for everything before it is computed once and each attempt only hashes the last two blocks. On GPU, that hash computation is offloaded to thousands of parallel threads.

When a match is found, the destination (391 bytes) and private keys are saved to a `.dat` file compatible with I2P router software.

### Tor v3

A Tor v3 onion address is the base32 encoding of an Ed25519 public key followed by a short checksum, so the prefix is decided by the public key alone. Each CPU core starts from a random key and steps to the next one by adding the curve's base point, which is far cheaper than generating a fresh key. Converting a curve point to public key bytes needs a field inversion, the expensive part, so the generator steps through 512 keys at a time and inverts them all with a single inversion (Montgomery's trick). On GPU, tens of thousands of threads do the same, each from its own starting point. Keys are saved in Tor's hidden service directory format.

## Configuration

The app remembers its settings and saves them as soon as you change one:

- **Network** — last selected network (I2P or Tor)
- **Prefix, Suffix or Contains** — what was last searched for
- **CPU cores** — how many cores to search with
- **GPU** — whether GPU acceleration is on
- **Keep searching after a match** and **Play sound on match**
- **Keys folder** — where **Save keys** puts the keys (see [Where keys are saved](#where-keys-are-saved))
- **Save keys automatically** — whether each match is saved as soon as it is found
- **Window size**
- **Update preferences** — skipped version tracking for the auto-updater

They are stored in `config.json` in your platform's config directory:

| Platform | File |
|---|---|
| Linux | `~/.config/i2p-vanitygen/config.json` |
| macOS | `~/Library/Application Support/i2p-vanitygen/config.json` |
| Windows | `%APPDATA%\i2p-vanitygen\config.json` |

Delete the file to go back to the defaults. Prefixes you type are never stored. The [headless CLI](#headless-cli) does not read this file; it takes everything from its options.

## Credits

Built with the following open-source libraries:

- [Gio](https://gioui.org) — cross-platform GUI framework for Go
- [filippo.io/edwards25519](https://github.com/FiloSottile/edwards25519) — Ed25519 elliptic curve operations
- [golang.org/x/crypto](https://pkg.go.dev/golang.org/x/crypto) — SHA-3/SHAKE-256 for Tor v3 address derivation
- [go-text/typesetting](https://github.com/go-text/typesetting) — text shaping and rendering
- [golang.org/x/image](https://pkg.go.dev/golang.org/x/image) — image processing support

## License

[MIT](LICENSE) — Copyright 2026 StormyCloud Inc
