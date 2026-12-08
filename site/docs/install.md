# More install options

The [quick start](./quick-start.md) installs `agent-marketplace` with the install script. This page covers other ways to install it.

`agent-marketplace` is one program file with no other runtime dependencies. Official downloads support macOS and Linux, on Intel (`amd64`) and ARM (`arm64`) processors; no Windows CLI or GUI download is published. Native Windows source testing covers only a limited contributor slice, not a supported build; see the [Windows contributor guide](https://github.com/Adyen/agent-marketplace/blob/main/docs/windows-contributors.md).

Pick a method below, then [check that it works](#verify). You also need [Git](./glossary.md#git) to install resources from Git registries. Run `git --version` to check.

::: tip Upgrading an existing installation
`agent-marketplace` refuses to load a root configuration file that doesn't declare `apiVersion: agent-marketplace/v4` (included fragments may omit it): commands exit with an error and the TUI shows it, naming the file. [Convert configuration before upgrading](./how-to/migrate-configuration.md) explains how to fix it.
:::

## Desktop app

Download the desktop app from the [latest release](https://github.com/Adyen/agent-marketplace/releases/latest).

- **macOS 12 or newer:** choose `agent-marketplace-gui-<tag>-macos-universal.dmg`. It works on Apple silicon and Intel Macs. Open the disk image and drag the app to Applications.
- **Linux:** choose the `.rpm` or `.deb` for your computer's `amd64` or `arm64` processor. Supported systems include Fedora, Ubuntu 22.04 or 24.04, Debian 12, and other distributions with WebKitGTK 4.1 and GTK 3. RHEL 9 is not supported.

The macOS app is ad-hoc signed. The first time you open it, right-click the app and choose **Open**. If macOS blocks it again, go to **System Settings → Privacy & Security** and choose **Open Anyway**.

When an update is available, click **Update** in the app. On macOS, the app downloads and verifies the update, replaces itself in place, and opens the new version. On Linux, it downloads and verifies the package, then opens it in your software installer. Restart the app after installing. Updates never download in the background.

The GUI uses the shared `update_check.enabled` setting. Set it to `false`, set `AGENT_MARKETPLACE_NO_UPDATE_CHECK` to a non-empty value, or run with a non-empty `CI` value to turn off release checks.

## From GitHub Releases

1. Find out which build your computer needs:

   ```bash
   uname -sm
   ```

   | Output | Platform in the file name |
   |---|---|
   | `Darwin arm64` | `darwin-arm64` (Mac with Apple silicon) |
   | `Darwin x86_64` | `darwin-amd64` (Mac with an Intel processor) |
   | `Linux x86_64` | `linux-amd64` |
   | `Linux aarch64` | `linux-arm64` |

2. Download that file from the [latest release](https://github.com/Adyen/agent-marketplace/releases/latest). Files are named `agent-marketplace-<version>-<os>-<arch>`. For v5.0.0 they are:

   ```text
   agent-marketplace-v5.0.0-darwin-arm64
   agent-marketplace-v5.0.0-darwin-amd64
   agent-marketplace-v5.0.0-linux-amd64
   agent-marketplace-v5.0.0-linux-arm64
   ```

3. Put the file on your `PATH`, the list of folders your terminal searches for commands. Pick one option below. In both, replace the file name with yours and run the commands in the folder that holds the download (usually `cd ~/Downloads`).

### Option A: install for every user in `/usr/local/bin`

`/usr/local/bin` is on the `PATH` on macOS and most Linux systems. Writing there needs administrator rights, so the last two commands start with `sudo`, which asks for your password:

```bash
chmod +x agent-marketplace-v5.0.0-darwin-arm64
sudo mkdir -p /usr/local/bin
sudo mv agent-marketplace-v5.0.0-darwin-arm64 /usr/local/bin/agent-marketplace
```

`chmod +x` marks the file as a program. `mv` moves it and renames it to `agent-marketplace` at the same time.

### Option B: install for your user only in `~/.local/bin`

This option doesn't need `sudo`:

```bash
chmod +x agent-marketplace-v5.0.0-darwin-arm64
mkdir -p ~/.local/bin
mv agent-marketplace-v5.0.0-darwin-arm64 ~/.local/bin/agent-marketplace
```

Many Linux systems already have `~/.local/bin` on the `PATH`. If yours doesn't (macOS doesn't by default), add it to your shell's startup file and open a new terminal window:

```bash
echo 'export PATH="$HOME/.local/bin:$PATH"' >> ~/.zshrc
```

That line is for zsh, the default shell on macOS. If you use bash, write to `~/.bashrc` instead.

### If macOS refuses to open the file

If macOS says it cannot open `agent-marketplace` because it cannot verify the developer, the download is quarantined. Remove the flag:

```bash
xattr -d com.apple.quarantine /usr/local/bin/agent-marketplace
```

Use `~/.local/bin/agent-marketplace` instead if you chose option B.

## With Go

With Go 1.27.4 or newer, you can install the newest code from the main branch:

```bash
go install github.com/Adyen/agent-marketplace/cmd/agent-marketplace@latest
```

This builds the latest commit on `main`, which may be newer than the latest release. Go can't select release tags for this module, so `@latest` never means a release. To install a release, either pin its commit with `go install` (below) or build it from source (next section).

To pin a specific release with `go install`, pass the commit of the release tag instead. For example, `v5.1.1` is commit `216362b4ef53`:

```bash
go install github.com/Adyen/agent-marketplace/cmd/agent-marketplace@216362b4ef53
```

A build installed this way reports the pseudo-version (`v0.0.0-20261109125335-216362b4ef53`), not the release tag.

Go puts the program in `$(go env GOBIN)` if set, otherwise `$(go env GOPATH)/bin` (usually `~/go/bin`). Add that folder to your `PATH` if it isn't there, as in option B. If Go reports a `404` or an authentication error during download, run `export GOPRIVATE="${GOPRIVATE:+$GOPRIVATE,}github.com/Adyen/agent-marketplace"` and try again. Go then downloads directly from GitHub with your Git credentials.

## From source

Clone the release tag and build it with `make`. This also requires Go 1.27.4 or newer:

```bash
git clone --branch v5.0.0 https://github.com/Adyen/agent-marketplace.git
cd agent-marketplace
make build
```

Leave out `--branch v5.0.0` to build the main branch instead. `make build` writes the program to `./agent-marketplace` in the repository folder. Copy it onto your `PATH` as described above. `make release` builds all four release platforms into `dist/`.

## Install script

Run the installer to detect your platform, download the latest release, verify its `SHA256SUMS`, and install to `~/.local/bin` without `sudo`:

```bash
curl -fsSL https://agent-marketplace.io/install.sh | bash
```

Set `AGENT_MARKETPLACE_VERSION` to pin a release or `AGENT_MARKETPLACE_INSTALL_DIR` to choose another directory. For example, with `vX.Y.Z` replaced by a release tag:

```bash
curl -fsSL https://agent-marketplace.io/install.sh | AGENT_MARKETPLACE_VERSION=vX.Y.Z AGENT_MARKETPLACE_INSTALL_DIR="$HOME/bin" bash
```

The checksum comes from the same release as the binary, so it confirms the download is intact, not who published it. To check authenticity, verify the asset against the release attestation with `gh release verify-asset <tag> agent-marketplace-<tag>-<os>-<arch> --repo Adyen/agent-marketplace`, for example `agent-marketplace-v5.0.3-darwin-arm64`.

To inspect the script first, download it with `curl -fsSL https://agent-marketplace.io/install.sh -o install.sh`, read it, then run `bash install.sh`. The installer refuses releases without a `SHA256SUMS` asset. v5.1.0 and later publish that asset; v5.0.3 and earlier do not. Use one of the other methods on this page for a release without it.

## Upgrade notices

About once a day the program checks GitHub for a newer release. When one exists, a command run in a terminal prints one `info:` line after it finishes, and the TUI shows the same notice once. The check never changes a command's output or exit status, and failed checks stay silent. Builds from `go install ...@latest` are compared by commit date, so the notice says a release came out after your build.

The check is skipped in CI (when `CI` is set), when standard error is not a terminal, and for `serve`, shell completion, and `--version`. To turn it off, set `AGENT_MARKETPLACE_NO_UPDATE_CHECK=1`, or add `update_check: {enabled: false}` to `~/.agents/config.yaml` (the file must declare `apiVersion: agent-marketplace/v4`). Development builds never check.

## Verify

Open a new terminal window and run:

```bash
agent-marketplace --version
```

The output depends on how you installed it:

| Installed with | Prints, for example |
|---|---|
| The install script | the release tag it installed |
| A release download | `v5.0.0` |
| `go install ...@latest` | a Go pseudo-version such as `v0.0.0-20260927180313-baeda4e602ab` |
| `make build` | the output of `git describe`: `v5.0.0` on the release tag, or something like `v5.0.0-3-gbaeda4e` on a later commit |
| A plain `go build` without version flags | a Go pseudo-version such as `v0.0.0-2026...`, or `dev` when Go recorded no version |

If the terminal answers `command not found`, the folder that holds the program isn't on your `PATH`. Run `echo $PATH` to see the list, and check that you opened a new terminal window after changing it. If it answers `permission denied`, the file isn't marked as a program yet: run `chmod +x` on it.

Teams that commit a lockfile need v4.0.9 or newer on every machine and CI runner that reads it. Earlier releases, including v4.0.8, reject the lockfile format that v4.0.9 writes.

`agent-marketplace` supports seven coding [harnesses](./glossary.md#harness). The [harnesses and output paths reference](./reference/harnesses-and-output-paths.md) lists them and where each one's files go.

## Next

Continue with the [quick start](./quick-start.md).
