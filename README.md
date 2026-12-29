# Crossplay Server

A desktop app that sets up and runs a Minecraft server where Java, Bedrock and mobile players can play together.
It finds what is already installed and asks before downloading anything else.

The server, its Java, the world and the backups live in `crossplay-server`, inside your home folder.

## Download

Get the latest version from [Releases](https://github.com/gwennocas/crossplay-server/releases/latest):

| System | File |
|---|---|
| Windows 10 or 11 | `CrossplayServer-Setup.exe` |
| Ubuntu 22.04, Debian 12, Mint 21 or newer | `crossplay-server_amd64.deb`, installed with `sudo apt install ./crossplay-server_amd64.deb` |
| Other Linux (needs GTK 3 and WebKitGTK 4.1) | `crossplay-server-linux-amd64.tar.gz` |

The Windows installer is not signed, so Windows may say it "protected your PC". Click **More info**, then **Run anyway**.
NixOS cannot run these files: [build it there](#build-on-linux).

## Use

1. Open the app and click the button next to anything that is missing.
2. Accept the Minecraft EULA and click **Start server**.
3. Under **Invite a friend**, get a Tailscale link, choose what your friend plays on, click **Copy message** and send it. [Tailscale](https://tailscale.com/download) does not work on consoles.

The server is on only while the app is open. Closing the window saves the world and stops it.
There is no whitelist: anyone in your Tailscale network, or with whom you shared this computer, can join.
Uninstalling the app keeps your worlds.

The app tells you when it has a new version: stop the server and click **Update app**. This works for the Windows installer and the `.deb` package.

## Build on Windows

Needs Go 1.27 or newer.

    go build -tags desktop,production -ldflags "-s -w -H windowsgui" -o bin/CrossplayServer.exe .

The installer needs [Inno Setup 6](https://jrsoftware.org/isinfo.php):

    iscc /DAppVersion=1.0.0 packaging\windows.iss

After changing the icon, run `go run github.com/tc-hib/go-winres@v0.3.3 make --in packaging/winres.json --arch amd64`.

## Build on Linux

The window has to be built on Linux itself.

Ubuntu, Mint or Debian, with Go 1.27 or newer:

    sudo apt install build-essential pkg-config libgtk-3-dev libwebkit2gtk-4.1-dev
    go build -tags desktop,production,webkit2_41 -ldflags "-s -w" -o bin/crossplay-server .

NixOS:

    nix-shell -p go gcc pkg-config gtk3 webkitgtk_4_1 --run 'go build -tags desktop,production,webkit2_41 -ldflags "-s -w" -o bin/crossplay-server .'

## Backups

**Back up now** copies the world, settings and programs to `backups` in the `crossplay-server` folder, even while people play.
**Update** and **Restore** make a backup of their own before changing anything.
**Update** only moves to a Minecraft version whose server is final. If it is in beta, the app explains the risks and offers **Update anyway**.
**Back up automatically** runs while the server is on, from every 5 minutes to every 30 days. You choose how many to keep, and the oldest automatic one is deleted past that.
Other backups are never deleted: remove the ones you don't need from that folder.

## Test

    go test ./...

Set `CROSSPLAY_E2E` to an empty folder to also install and run a real server on ports 25575 and 19142.
That accepts the [Minecraft EULA](https://aka.ms/MinecraftEULA) on your behalf.

## Layout

- `main.go`: the window and what it can call
- `frontend/`: the page shown in the window
- `internal/server/`: install, update, back up and run the server; `live.go` reads players, rules and problems from the console; `platform_*.go` holds what differs per system
- `packaging/`: icon, Windows installer and Linux package

## Release

Push a tag such as `v1.0.1`. GitHub Actions tests, builds and publishes the files.

## License

[Apache 2.0](LICENSE). The Iosevka font has [its own license](frontend/iosevka-LICENSE.txt). Not affiliated with Mojang, Microsoft, PaperMC, GeyserMC or Tailscale.
Their programs are downloaded from their own sites and keep their own licenses.
