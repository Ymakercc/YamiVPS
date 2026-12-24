# ![YamiVPS](docs/images/yamivps.svg)

**Manage Linux VPS hosts from a Windows desktop.** Check resources, edit files, manage services, Docker and Nginx sites, and open a terminal when you need one. No agent has to be installed on the server.

[简体中文](README.md) · [Security](SECURITY.md) · [Privacy](PRIVACY.md) · [Changes](CHANGELOG.md) · [Documentation in Chinese](docs/README.md)

> **M9.0 development preview · Windows 11 x64 · Simplified Chinese interface · Unsigned**
>
> This is source code for testing. There is no official release and no usable installer. Start with a test server that you can rebuild, not a production host. See [current status](#current-status) for what has been verified.

![Host overview with CPU, memory, root partition and recent trends](docs/images/overview.png)

| Files | Docker containers | Nginx sites |
| --- | --- | --- |
| [![Browse directories, preview files and edit text](docs/images/files.png)](docs/images/files.png) | [![Container state, ports and resource use](docs/images/docker.png)](docs/images/docker.png) | [![Edit a site's domain, upload size and configuration text](docs/images/nginx.png)](docs/images/nginx.png) |

Screenshots come from the M9.0 interface tests. Hosts and readings are fictional.

## What you can do

- **Connect** with a key in the Windows SSH Agent or a password typed each time. Verify the host fingerprint on first contact. Save up to 200 hosts and connect to four at once. A local SOCKS5 proxy is supported.
- **Check a host**: CPU, memory, root partition, network and recent trends, plus processes, logs, disks and network diagnostics. History and alerts are recorded while connected.
- **Use terminals** in tabs and split panes. Their content stays when you change pages.
- **Manage files**: browse, preview, edit, upload and download, including several files or a whole folder. Administrator mode can change directories such as `/etc` and `/var/www`. Files are backed up before they are overwritten, and the latest 20 versions of each can be restored.
- **Control services and processes**: start, stop, restart, reload, enable or disable a service, or end a process.
- **Manage Docker**: start and stop containers and Compose projects, edit Compose files and `.env`, then pull images and update. You can also deploy a new project of one to four services from a form.
- **Manage Nginx sites**: edit, create, enable and disable sites, including those with a reverse proxy or certificates. `nginx -t` runs after each save, and the original file is restored if the check fails.
- **Back up and move**: keep an encrypted local backup, or export one protected by a passphrase and import it on another computer. Neither contains passwords or private keys.

## Security

- A host whose fingerprint differs from the saved one is not connected and is quarantined. Login passwords are not saved. Private keys stay in the Windows SSH Agent.
- Administrator mode uses the sudo rights that already exist on the server. If a password is needed, a system window asks for it, and it stays in memory only while access is granted.
- Host profiles are encrypted on your computer. YamiVPS has no cloud service of its own and does not upload them.
- The default balanced mode does not interrupt routine work. Restarting, stopping and overwriting ask once. High-risk actions need Windows Hello every time. A strict mode is available in settings.
- In balanced mode, connections stay open behind the lock screen and some data remains in memory. See the [security modes](docs/guides/m90.md) in Chinese.

## Current limits

- Editing files and administrator mode need Python 3.8 or later on the server. Docker deployment needs Docker Engine 28 or later.
- Administrator mode does not work with sudo that asks for a second factor.
- Renewal reminders only work for hosts under continuous monitoring (持续监控), not for hosts added with the main button (添加服务器).
- History and alerts are recorded only while connected. History is not kept long term unless you turn that on.
- Files outside the `YamiVPS` directory cannot be renamed, moved or deleted. SSH, account and network configuration is view-only.
- Containers that publish the current SSH port, or whose ports cannot be verified, are view-only.
- Nginx changes take effect only after you reload Nginx from the page. New sites use port 80, and certificates are not issued.
- A failed Compose update does not return to the old image. Local images are not rebuilt. Only projects that already have containers are listed.
- Form deployment does not support private registries.

## Current status

| Area | Status |
| --- | --- |
| First M9.0 test build (commit `7513c8f`) | Built on one Windows 11 x64 computer. 222 automated tests passed, 0 failed, 10 were skipped because their test environment was missing |
| All later changes, including speed, files, Docker, Nginx, sudo passwords, history, alerts and portable backups | Tested only in the cloud with synthetic data, using the real Nginx, Docker Compose and sudo programs. In an emulated Windows environment, 218 Go tests passed, 10 were skipped and 11 failed. The same 11 failed there before the changes. Not yet retested on real Windows |
| Windows Hello, real servers and long runs | Not yet verified for M9.0 |
| ARM64 servers | Not yet verified |
| Installer | You can build it, but it is unsigned and therefore refuses to install. Its window has not been tested |

## Try it

You need Windows 11 x64, Git, PowerShell 7.3 or later, Go, Node.js and WebView2.

Download and double-click [test-preview.cmd](scripts/test-preview.cmd). It downloads the code, runs the automated tests and builds the app. Results and `YamiVPS-M9.0.exe` are saved in `%LOCALAPPDATA%\YamiVPS-Test\results`. The tests do not contact a server or open an existing workspace.

The app is unsigned, so Windows may warn about an unknown publisher. Run only a build you made yourself, and keep Windows protections enabled. M9.0 uses its own workspace, which starts empty. You can import from an earlier version, whose data is left unchanged.

## License and distribution

Original YamiVPS source and documentation are licensed under the [Mozilla Public License 2.0](LICENSE). See [NOTICE](NOTICE) for scope. Commercial use is permitted. When distributing executables, tell recipients how to obtain the corresponding MPL-covered source, including distributed modifications. Retain applicable notices and follow the terms of third-party components.

[Contributing](CONTRIBUTING.md) · [Third-party notices](THIRD_PARTY_NOTICES.md) · [Branding](BRANDING.md) · [Report a vulnerability privately](https://github.com/Ymakercc/YamiVPS/security/advisories/new)
