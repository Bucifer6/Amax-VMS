# Amax VMS

An internal video management system for Amax sites: ONVIF camera discovery, recording, live and recorded streaming, with client apps for Windows, macOS, Linux, iOS and Android.

The design is in the spec: https://claude.ai/artifact/5nyjZkDVwnKZCTWS58XJyS

## Layout

| Folder | What it is |
| --- | --- |
| `server/` | The Go server: camera discovery, recording, streaming and the HTTPS API |
| `client/` | The Flutter client app (coming in step 3) |

## Running the server

Download the binary for your platform from the Releases page, or build it with Go 1.24 or newer:

```sh
cd server
go build ./cmd/amaxvms
./amaxvms serve            # HTTPS API on port 7443, data in ./data
./amaxvms discover         # list ONVIF cameras on this network
```

On first run the server creates a self-signed TLS certificate and an admin API token in its data folder, and prints the token once. Pass it as `Authorization: Bearer <token>`:

```sh
curl -k https://localhost:7443/api/v1/health
curl -k -X POST -H "Authorization: Bearer $(cat data/admin.token)" https://localhost:7443/api/v1/cameras/discover
```

ONVIF discovery uses UDP multicast, so the server must be on the same network segment as the cameras, and the firewall must allow UDP port 3702.
