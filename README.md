# Xray-Neo

Independent [Xray-core](https://github.com/XTLS/Xray-core) line with a lightweight experience.

Same configs and protocols as upstream. Default branch is `master`.

## Contributions

This project does **not** accept contributions.

Bug reports, feature requests, and pull requests for protocol or shared Xray behavior should go to upstream [XTLS/Xray-core](https://github.com/XTLS/Xray-core). Do not open them here.

## Build

Requires a recent Go toolchain (see `go.mod`).

```bash
CGO_ENABLED=0 go build -o xray-neo -trimpath -buildvcs=false -ldflags="-s -w -buildid=" -v ./main
```

Windows (PowerShell):

```powershell
$env:CGO_ENABLED=0
go build -o xray-neo.exe -trimpath -buildvcs=false -ldflags="-s -w -buildid=" -v ./main
```

## Docs & usage

Config, protocols, and examples follow Project X:

- [Documentation](https://xtls.github.io)
- [Xray-examples](https://github.com/XTLS/Xray-examples)
- [REALITY](https://github.com/XTLS/REALITY)

## Upstream

[XTLS/Xray-core](https://github.com/XTLS/Xray-core) is the protocol and feature source of truth. This repo is an independent line, not an official Project X release channel.

## License

[Mozilla Public License Version 2.0](LICENSE)
