# XELO

> Real-time log tail monitoring system

XELO is a tool for monitoring, filtering, searching and visualizing logs in real time. It tails Redpanda topics as logs arrive and streams them to the browser over SSE (Server-Sent Events). There they are shown in a fast, colorized terminal view (`xterm.js` + WebGL).

- **Monitor**: follow several topics live in one screen, with throughput (msg/s) and a status indicator.
- **Filter & search**: narrow the stream instantly by any value in a record, including nested and hidden fields.
- **Visualize**: color-coded HTTP status, latency and topics; switch between formatted lines, aligned fields and JSON; pick the fields that matter for each topic.

![XELO tailing several topics live and cycling through the Formatted, Fields, JSON and JSON pretty views](docs/media/xelo-preview.gif)

▶ **[Watch the full walkthrough video (MP4, 45 s)](docs/media/xelo-preview.mp4)**: picking topics, filtering, appearance settings, presentation mode, the field picker and all four view modes.

![XELO main screen: four topics tailed at once, colorized by topic, HTTP status and latency](docs/media/01-overview.png)

## Key Features
- **Safe (read-only):** No web shell / PTY is exposed; only topics on the allowlist (`ALLOWED_TOPICS`) can be read.
- **No impact on ClickHouse:** Reads partitions directly from the latest offset (`AtEnd`), without creating a consumer group or committing offsets.
- **Optimized for presentation:** ANSI colorization by HTTP status / latency / topic, selectable display speed (20/60/150/Full lines/s), quick filtering (`/` to focus the filter box, `Esc` to clear), Pause (`Space`), Clear (`C`), and full-screen Presentation mode (`F`).
- **JSON log views (`V`):** 4 view modes that switch instantly (recent logs are redrawn, no reconnect needed):
  - `Formatted`: log lines pre-formatted per topic type (as before).
  - `Fields`: aligned `key=value` columns, colored by data type (status code, level, IP, numbers...).
  - `JSON`: one JSON line per record, with syntax highlighting.
  - `JSON pretty`: multi-line, indented JSON.
- **Choose fields to watch (`S`):** The *Fields* panel auto-detects fields from the live log stream (including nested fields such as `extra.host`) and is configured per topic: tick to select, reorder, search, or type a path and press `Enter` to add a field that hasn't appeared yet. Applies to the `Fields`, `JSON`, and `JSON pretty` modes; if no field is selected, all fields are shown. Selections are saved in the browser.
- **Filter on any value:** The filter box searches all values of the JSON record (including nested or hidden fields).
- **Appearance customization (`T`):** 16 dark themes (default Night Owl; plus NULL Graphite, Tabby Default, Dracula, One Dark, Monokai, Nord, Solarized Dark, Gruvbox Dark, Tokyo Night, Catppuccin Mocha, GitHub Dark, Material, Ayu Dark, Cobalt2, Tomorrow Night...), 12 monospace fonts (default IBM Plex Mono; JetBrains Mono, Fira Code...), font size (`+` / `-`, `0` to reset) and line spacing. Preferences are saved in the browser (localStorage).

## Screenshots

<table>
  <tr>
    <td width="50%"><img src="docs/media/02-topics.png" alt="Topic picker with several allowed topics selected" /><br /><b>Topic picker</b>: tail several allowed topics at once.</td>
    <td width="50%"><img src="docs/media/07-filter.png" alt="Logs filtered live by the value 500" /><br /><b>Live filter</b> (<code>/</code>): matches any value in the record, here <code>500</code>.</td>
  </tr>
  <tr>
    <td><img src="docs/media/03-fields-view.png" alt="Fields view with aligned key=value columns" /><br /><b>Fields view</b>: aligned <code>key=value</code> columns, colored by type.</td>
    <td><img src="docs/media/04-json-view.png" alt="JSON view with one syntax-highlighted record per line" /><br /><b>JSON view</b>: one syntax-highlighted record per line.</td>
  </tr>
  <tr>
    <td><img src="docs/media/05-json-pretty.png" alt="JSON pretty view with indented multi-line records" /><br /><b>JSON pretty</b>: indented, multi-line records.</td>
    <td><img src="docs/media/06-field-picker.png" alt="Fields panel with auto-discovered fields selected and ordered per topic" /><br /><b>Field picker</b> (<code>S</code>): auto-discovered fields, chosen and ordered per topic.</td>
  </tr>
  <tr>
    <td><img src="docs/media/08-appearance.png" alt="Appearance panel with theme, font, font size and line height" /><br /><b>Appearance</b> (<code>T</code>): themes, fonts, font size and line height.</td>
    <td><img src="docs/media/09-presentation.png" alt="Full-screen presentation mode showing only the log stream" /><br /><b>Presentation mode</b> (<code>F</code>): full screen, logs only.</td>
  </tr>
</table>

> Screenshots and video were captured with sample data (`DEMO_MODE=true`); all hosts, users and IP addresses shown are synthetic.

## Quick Start with Docker Compose

```bash
cd xelo
docker compose up -d --build
```

Then open your browser at: `http://<server-ip>:8080`

## Prebuilt Image

Every merge into `main` that passes the tests publishes an image (linux/amd64) to the GitHub Container Registry:

| Tag | Use |
| :--- | :--- |
| `ghcr.io/bachns/xelo:<commit>` | One exact version (full commit hash). Use it in production, and to roll back |
| `ghcr.io/bachns/xelo:latest` | The newest `main` |

## Try It with Sample Data (no Redpanda connection required)

```bash
docker run --rm -p 8080:8080 -e DEMO_MODE=true xelo:latest
```

## Environment Variables
| Variable | Default | Description |
| :--- | :--- | :--- |
| `LISTEN_ADDR` | `:8080` | HTTP listen address |
| `REDPANDA_BROKERS` | `192.0.2.44:9092,...` | List of Redpanda brokers |
| `ALLOWED_TOPICS` | `vgca_ads_logs,va.nginx.*,...` | Comma-separated topics or wildcard patterns (`*` auto-discovers all topics from Redpanda) |
| `EXCLUDED_TOPICS` | `_*,connect-*` | Comma-separated topic patterns to hide/block (applied after `ALLOWED_TOPICS`) |
| `DEFAULT_TOPIC` | `vgca_ads_logs` | Topic shown by default when the page opens |
| `DEFAULT_RATE` | `60` | Default lines-per-second limit (`0` = Full) |
| `DEMO_MODE` | `false` | Set to `true` to generate sample logs for UI testing |
| `DEMO_RATE` | `25` | Demo records per second per topic (only with `DEMO_MODE=true`); raise it (e.g. `20000`) to load-test |
| `AUTH_PASSWORD` | *(random 8 chars)* | Login password; if omitted, an 8-character password is generated on startup and printed to logs. With SSO configured, password sign-in is off unless this is set |
| `PUBLIC_URL` | *(empty)* | Address users open XELO at, e.g. `https://logs.example.com`. Required for SSO |
| `OIDC_ISSUER` | *(empty)* | Keycloak realm URL, e.g. `https://sso.example.com/realms/acme`. Setting it turns SSO on |
| `OIDC_NAME` | `SSO` | Name on the SSO button: `ACME SSO` gives "Sign in with ACME SSO" |
| `OIDC_CLIENT_ID` | *(empty)* | Keycloak client ID |
| `OIDC_CLIENT_SECRET` | *(empty)* | Client secret (leave empty for a public client) |
| `OIDC_ALLOWED_ROLES` | *(empty)* | Comma-separated roles that may sign in: realm roles, or roles of this client. Required for SSO; `*` lets in every account of the realm |

## Keycloak SSO

1. In the realm, create an **OpenID Connect** client, for example `xelo`:
   - *Client authentication*: on. *Authentication flow*: only **Standard flow**.
   - *Valid redirect URIs*: `<PUBLIC_URL>/auth/callback`
   - *Valid post logout redirect URIs*: `<PUBLIC_URL>/login`
   - *Advanced → Proof Key for Code Exchange*: `S256` (recommended)
2. In the client's *Roles* tab, create the role `viewer` and assign it to the users or groups that may read logs. A realm role named `viewer` is accepted too, so check that the realm does not already use that name for something else.
3. Put the settings in `.env` and restart:

   ```bash
   PUBLIC_URL=https://logs.example.com
   OIDC_ISSUER=https://sso.example.com/realms/acme
   OIDC_CLIENT_ID=xelo
   OIDC_CLIENT_SECRET=...
   OIDC_ALLOWED_ROLES=viewer
   OIDC_NAME=ACME SSO
   ```

   Set `AUTH_PASSWORD` as well to keep the password form as a fallback.

Notes:
- The XELO server itself must be able to reach `OIDC_ISSUER` over HTTPS. It starts even if Keycloak is down, and tries again at each sign-in.
- If Keycloak's certificate comes from a private CA, mount a folder with the root certificate (PEM) into the container and set `SSL_CERT_DIR` to it, e.g. `SSL_CERT_DIR=/certs`. The public CAs stay trusted.
- An SSO session lasts 8 hours, then open streams stop and the user signs in again. A role removed in Keycloak therefore takes effect within 8 hours (restart XELO to apply it at once).
- *Sign out* ends both the XELO session and the Keycloak session.
- The client's roles must be in the access token. Keycloak does this by default through the `roles` client scope.

## Performance notes

- **Work is proportional to what is shown, not to topic volume.** Records are parsed and formatted lazily and only once, when a viewer actually needs the line. A viewer capped at 60 lines/s on a 20,000 msg/s topic costs the server ~60 formats per second (about 5x less CPU per dropped record than formatting everything).
- **Fan-out is cheap.** The SSE frame is encoded once per record and shared by all viewers, subscriber lookup is lock-free, and bursts are written with a single flush. With "No limit" and 20 viewers this is ~3x faster than encoding per viewer.
- **The browser batches output** (one terminal write per animation frame) and stops rendering while its tab is hidden; history is redrawn when you come back.
- Benchmarks: `go test -run xxx -bench . ./...` (formatter cost, and the SSE handler with 1/5/20 viewers).
