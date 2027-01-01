# Installing Spolia

Pick one install route. Homebrew, Scoop and the Linux packages are the easiest to keep up to date, pre-built release binaries need nothing installed, Docker is useful for isolated runs, and source builds are best for development.

## Homebrew (macOS and Linux)

```bash
brew install anastylosis/tap/spolia
```

## Scoop (Windows)

```powershell
scoop bucket add anastylosis https://github.com/Anastylosis/homebrew-tap
scoop install anastylosis/spolia
```

## Pre-built binary

Download the archive for your platform from the [latest release](https://github.com/Anastylosis/Spolia/releases/latest), extract it, and put `spolia` on your `PATH`.

Asset names follow this pattern:

```text
spolia-<version>-<os>-<arch>.tar.gz
spolia-<version>-windows-amd64.zip
```

Release builds currently target:

| OS | Architectures |
|---|---|
| Linux | `amd64`, `arm64` |
| macOS | `amd64`, `arm64` |
| Windows | `amd64` |

Linux example:

```bash
VERSION=$(curl -sIL -o /dev/null -w '%{url_effective}' https://github.com/Anastylosis/Spolia/releases/latest | sed 's|.*/||')
ARCH=amd64

curl -LO "https://github.com/Anastylosis/Spolia/releases/download/${VERSION}/spolia-${VERSION}-linux-${ARCH}.tar.gz"
tar xzf "spolia-${VERSION}-linux-${ARCH}.tar.gz"
sudo install -m 0755 spolia /usr/local/bin/spolia
spolia --version
```

macOS example:

```bash
VERSION=$(curl -sIL -o /dev/null -w '%{url_effective}' https://github.com/Anastylosis/Spolia/releases/latest | sed 's|.*/||')
ARCH=arm64    # use amd64 for Intel Macs

curl -LO "https://github.com/Anastylosis/Spolia/releases/download/${VERSION}/spolia-${VERSION}-darwin-${ARCH}.tar.gz"
tar xzf "spolia-${VERSION}-darwin-${ARCH}.tar.gz"
sudo install -m 0755 spolia /usr/local/bin/spolia
spolia --version
```

Windows PowerShell example:

```powershell
$Version = (Invoke-RestMethod -Uri "https://api.github.com/repos/Anastylosis/Spolia/releases/latest").tag_name

Invoke-WebRequest -Uri "https://github.com/Anastylosis/Spolia/releases/download/$Version/spolia-$Version-windows-amd64.zip" -OutFile spolia.zip
Expand-Archive -Path spolia.zip -DestinationPath .

New-Item -ItemType Directory -Force -Path "$env:USERPROFILE\bin" | Out-Null
Move-Item -Force spolia.exe "$env:USERPROFILE\bin\spolia.exe"
[Environment]::SetEnvironmentVariable("Path", "$env:Path;$env:USERPROFILE\bin", "User")
```

Restart the shell after changing `PATH`, then run:

```powershell
spolia --version
```

## Linux packages

Each tagged release publishes `.deb` and `.rpm` packages.

```bash
TAG=$(curl -sIL -o /dev/null -w '%{url_effective}' https://github.com/Anastylosis/Spolia/releases/latest | sed 's|.*/||')
VERSION=${TAG#v}
ARCH=amd64

# Debian / Ubuntu
curl -LO "https://github.com/Anastylosis/Spolia/releases/download/${TAG}/spolia_${VERSION}_${ARCH}.deb"
sudo dpkg -i "spolia_${VERSION}_${ARCH}.deb"

# Fedora / RHEL
curl -LO "https://github.com/Anastylosis/Spolia/releases/download/${TAG}/spolia-${VERSION}-1.x86_64.rpm"
sudo rpm -i "spolia-${VERSION}-1.x86_64.rpm"
```

Arch Linux:

```bash
yay -S spolia
```

## Docker

```bash
docker pull ghcr.io/anastylosis/spolia:latest
docker run --rm ghcr.io/anastylosis/spolia:latest --help
```

For real downloads, mount an output directory:

```bash
docker run --rm \
  --user "$(id -u):$(id -g)" \
  -v "$PWD/downloads:/data" \
  -w /data \
  ghcr.io/anastylosis/spolia:latest \
  'https://pixeldrain.com/l/<id>'
```

See [docker.md](docker.md) for config mounts, credentials, image tags, and troubleshooting.

## From source

Requires Go 1.26.12 or newer, matching the `go` directive in [go.mod](../go.mod).

```bash
git clone https://github.com/Anastylosis/Spolia
cd Spolia
make build
./spolia --version
```

Or install directly:

```bash
go install github.com/Anastylosis/Spolia/cmd/spolia@latest
```
