# Amax VMS

An internal video management system for Amax sites: ONVIF camera discovery, recording, live and recorded streaming, with client apps for Windows, macOS, Linux, iOS and Android.

The design is in the spec: https://claude.ai/artifact/5nyjZkDVwnKZCTWS58XJyS

## Layout

| Folder | What it is |
| --- | --- |
| `server/` | The Go server: camera discovery, recording, streaming and the HTTPS API |
| `client/` | The Flutter client app (coming in step 3) |

## Running the server

Download the binary for your platform from the Releases page, or build it with Go 1.26 or newer:

```sh
cd server
go build ./cmd/amaxvms
./amaxvms serve            # HTTPS API on port 7443, data in ./data
./amaxvms discover         # list ONVIF cameras on this network
./amaxvms probe -user admin -pass PASSWORD 192.168.1.20   # read one camera's streams
```

On first run the server creates a self-signed TLS certificate and an admin API token in its data folder, and prints the token once. Pass it as `Authorization: Bearer <token>`:

```sh
curl -k https://localhost:7443/api/v1/health
curl -k -X POST -H "Authorization: Bearer $(cat data/admin.token)" https://localhost:7443/api/v1/cameras/discover
```

ONVIF discovery uses UDP multicast, so the server must be on the same network segment as the cameras, and the firewall must allow UDP port 3702.

## Camera API

All endpoints except health need `Authorization: Bearer <admin token>`.

| Method and path | What it does |
| --- | --- |
| `GET /api/v1/health` | Server status and version |
| `POST /api/v1/cameras/discover` | Lists ONVIF cameras that answer on the local network |
| `POST /api/v1/cameras` | Adds a camera: `{"address": "192.168.1.20", "username": "admin", "password": "...", "name": "Front door"}`. The server reads its model and streams over ONVIF |
| `GET /api/v1/cameras` | Lists cameras and their streams |
| `GET /api/v1/cameras/{id}` | One camera |
| `DELETE /api/v1/cameras/{id}` | Removes a camera |

Camera passwords are stored encrypted (AES-GCM) in `data/amaxvms.db`, with the key in `data/secret.key`. Back up both together.

### Camera notes

- **Avigilon H3A:** ONVIF must be enabled with an ONVIF user created in the camera's web page. It supports ONVIF Profile S with H.264 and MJPEG.
- **Axis:** add an ONVIF user under System > Accounts > ONVIF accounts. Profile T cameras such as the P3268-LVE also offer H.265.
- If a camera's clock is wrong, the server corrects for the difference when it logs in, but keeping cameras on NTP avoids problems.
