<p align="center"><img src="docs/images/yamivps.svg" alt="YamiVPS"></p>

<p align="center"><b>Manage your Linux VPS from the Windows desktop</b><br>
Monitoring, files, terminals, Docker and Nginx in one window</p>

<p align="center">
<a href="LICENSE"><img alt="License MPL-2.0" src="https://img.shields.io/badge/license-MPL--2.0-7c83f7"></a>
<img alt="Platform Windows 11 x64" src="https://img.shields.io/badge/platform-Windows%2011%20x64-3a86c8">
<img alt="Status preview" src="https://img.shields.io/badge/status-preview-d9903d">
</p>

<p align="center"><a href="README.md">简体中文</a> · <b>English</b> · <a href="docs/README.md">Documentation (Chinese)</a> · <a href="CHANGELOG.md">Changes (Chinese)</a></p>

![Host overview with CPU, memory, root partition and recent trends](docs/images/overview.png)

YamiVPS connects to your servers over SSH and turns everyday administration into a graphical interface. It needs no agent on the server, and your host list stays encrypted on your own computer. The interface is in Simplified Chinese.

> [!NOTE]
> This is the 0.9.0 preview. There is no signed installer yet, so you build it from source. Try it on a test server first. See the [test status](docs/development/testing.md#测试状态) (in Chinese) for what has been verified.

## Features

- **Monitoring**: live CPU, memory, disk and network readings, with history and alerts
- **Files**: browse, edit, upload and download, including whole folders. Files are backed up before they are overwritten and can be restored
- **SSH terminal**: tabs and split panes that keep their content when you change pages
- **Docker**: start and stop containers and Compose projects, edit Compose files, pull images and update
- **Nginx**: create and edit sites. The configuration is checked on save, and the original is restored if the check fails
- **Services and processes**: read logs, control services and end processes
- **Backup**: export your settings encrypted with a passphrase and import them on another computer

| Files | Docker containers | Nginx sites |
| --- | --- | --- |
| [![Browse directories, preview files and edit text](docs/images/files.png)](docs/images/files.png) | [![Container state, ports and resource use](docs/images/docker.png)](docs/images/docker.png) | [![Edit a site's domain, upload size and configuration text](docs/images/nginx.png)](docs/images/nginx.png) |

## Quick start

You need Windows 11 x64, [Git](https://git-scm.com), [PowerShell 7.3+](https://learn.microsoft.com/powershell/), [Go](https://go.dev) and [Node.js](https://nodejs.org).

1. Download [test-preview.cmd](scripts/test-preview.cmd) and double-click it. It downloads the source, runs the automated tests and builds the app.
2. Open the newest folder in `%LOCALAPPDATA%\YamiVPS-Test\results` and run `YamiVPS-M9.0.exe`.
3. Click 添加服务器 to add your first server. Have its ED25519 host fingerprint ready.

You can also clone the repository and [build it yourself](docs/development/build.md) (in Chinese).

## Security

- You verify the host fingerprint on first contact. If it changes later, YamiVPS refuses to connect.
- Login passwords are not saved. Private keys stay in the Windows SSH Agent.
- Restarting, stopping and overwriting ask for confirmation. High-risk actions need Windows Hello.
- There is no cloud account, and your host list is never uploaded.

Please [report vulnerabilities privately](SECURITY.md).

## Contributing

[Issues](https://github.com/Ymakercc/YamiVPS/issues/new/choose), documentation fixes and pull requests are welcome, in Chinese or English. Start with the [contributing guide](CONTRIBUTING.md).

## License

[MPL-2.0](LICENSE). You may use, modify and sell it. If you distribute a modified program, make the corresponding source available. See also the [third-party notices](THIRD_PARTY_NOTICES.md) and [name and logo](BRANDING.md).
