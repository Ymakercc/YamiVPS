# ![YamiVPS](docs/images/yamivps.svg)

> **M8.8.2 development preview · Windows 11 x64 · Unsigned**
>
> Start with the [handoff and build instructions](CLAUDE.md), [M8.8.1 validation record](docs/development/M8.8.1-validation.md) and [Docker guide](docs/guides/m88.md) in Chinese. This branch adds session tabs, scoped sudo, file recovery, Nginx site editing and Docker deployment. M8.8.1 initializes new volumes for non-root workloads. Interactive acceptance is pending. The RC1 overview below describes the earlier release candidate.

**Manage Linux VPS hosts from a Windows desktop.** Find a host that needs attention, inspect the performance graph around an alert, then check logs, browse files over SFTP or open an SSH terminal.

[简体中文](README.md) · [Security](SECURITY.md) · [Privacy](PRIVACY.md) · [Changes](CHANGELOG.md) · [Documentation in Chinese](docs/README.md)

> **1.0 RC1 security update · Windows 11 x64 · Simplified Chinese interface**
>
> This revision uses a separate local workspace. If it opens empty, leave your previous files in place and review [storage and migration](PRIVACY.md). Keep the original installer for maintenance. See the [change log](CHANGELOG.md).
>
> Source preview for isolated testing. No signed installer is available. Setup rejects unsigned builds. Keep Windows security protections enabled. Original project source is available under [MPL-2.0](LICENSE).

![Host overview with resource trends and a read-only session](docs/images/overview.png)

| [Fleet](docs/images/fleet.png) | [Performance history](docs/images/performance.png) |
| --- | --- |
| [![Sort hosts by status](docs/images/fleet.png)](docs/images/fleet.png) | [![Inspect gaps in CPU measurements](docs/images/performance.png)](docs/images/performance.png) |

These M6.5 screenshots use simulated hosts and readings. Some controls and labels have changed in RC1.

## What you can do

- Save up to 200 hosts and keep up to five sessions open. Distinguish stale readings from connection failures.
- Inspect memory pressure, swap activity, CPU trends and gaps in monitoring. Open the graph at the time of an alert.
- Check services, containers and logs. Browse, edit and transfer files over SFTP.
- Track renewal dates and costs locally by currency. YamiVPS does not make payments.

## Build the candidate

Use a clean Windows 11 x64 checkout of `release/1.0-rc1` with Git, PowerShell 7.3+, Go 1.27.5, Node.js 22.22.1, npm 10, WebView2 and the 64-bit .NET Framework 4.x C# compiler. Run from the repository root.

```powershell
./scripts/pipeline.ps1 -Action current
```

Check the printed output directory for `manifest.json` and `YamiVPS.exe`. The manifest should identify an internal `current` build with version `1.0.0.0`. The legacy package command builds an older version. See the [build guide](docs/development/build.md) for offline builds, UI tests and Windows short-path troubleshooting.

## First connection

Use Windows Hello, the Windows OpenSSH client and SSH Agent. Start with a non-root monitoring account on a test host. Verify its ED25519 host fingerprint through an independent channel before connecting. An interactive terminal requires a separate non-root account and key.

Read-only controls apply inside the client. Restrict permissions on the server as well. Locking the workspace ends local sessions and monitoring. Work already accepted by the server may continue. Gaps in observations do not establish downtime.

[Connection guide](docs/guides/first-connection.md) · [Data and backups](PRIVACY.md) · [Contributing](CONTRIBUTING.md)

## License and distribution

Original YamiVPS source and documentation are licensed under the [Mozilla Public License 2.0](LICENSE). See [NOTICE](NOTICE) for scope. Commercial use is permitted. When distributing executables, tell recipients how to obtain the corresponding MPL-covered source, including distributed modifications. Retain applicable notices and follow the terms of third-party components.

[Third-party notices](THIRD_PARTY_NOTICES.md) · [Branding](BRANDING.md) · [Report a vulnerability privately](https://github.com/Ymakercc/YamiVPS/security/advisories/new)
