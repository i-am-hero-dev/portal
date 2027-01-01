# files-proxy — open your own files from task links

**files-proxy** is a small program you run on the computer that has your files (a home server, a Mac, a NAS). Once it is running, a task can link to a file on that computer, like `vault:notes/projects/plan.md`. Clicking the link opens the file in any browser: on your phone, on a work laptop, or for an agent with `curl`. You don't need to copy the file anywhere.

## What it exposes, and what it does not

- Only files that **a link on one of your own tasks** points to. Your iamhero signs each link when you click it. The link works **once** and for **10 minutes**, and it gives that one file to the one network that opened it for 2 hours (long enough to watch a video).
- **An HTML page opens its folder.** A link to `site/index.html` lets that page load the files next to it and below it (`./img.png`, `assets/app.js`) for the same 2 hours, so reports and small sites work. Whoever holds the page's session could fetch other files in that folder **by name**. Keep private files out of folders that hold HTML pages you link. A page directly in the root folder opens only itself.
- **Never** exposed: the list of files in the folder, other folders, files outside the folder (symlinks pointing out are refused), and these names at any depth: `.env*`, `.git`, `.stversions`, `.stfolder`, `.stignore`.
- files-proxy cannot sign links itself. It only holds iamhero's *public* keys, so a stolen machine cannot open more files than links you already issued.
- Links from other iamhero users never open on your machine, and yours never open on theirs. Every link names the one source it is for.
- Every link that is minted and every file that is opened (time, IP, browser, file) goes to your iamhero audit log.
- **Revoke:** Profile → Vaults → **Disable**. Its links stop opening at once, and the machine is refused until you enable it again.

## 1. Add a vault in iamhero

Profile → **Vaults** → type a name (`studio`, `nas`, letters, digits, `_` and `-`) → **+**. iamhero shows a command with a one-time code. The code works once and only for 15 minutes; **New code** gives you a new one.

Agents can do the same with the MCP tool `vault_create {"name":"studio"}`.

## 2. Download files-proxy

Pick your platform: `linux-amd64`, `linux-arm64` (Raspberry Pi 4/5, ARM servers) or `darwin-arm64` (Apple Silicon Mac).

```sh
P=linux-amd64     # or linux-arm64, darwin-arm64
curl -fsSLO https://iamhero.dev/downloads/files-proxy/files-proxy-$P
curl -fsSLO https://iamhero.dev/downloads/files-proxy/SHA256SUMS
grep " files-proxy-$P\$" SHA256SUMS | shasum -a 256 -c -    # must print: OK
chmod +x files-proxy-$P && sudo mv files-proxy-$P /usr/local/bin/files-proxy
files-proxy version
```

No sudo (common on a Mac)? Put it in your home instead: `mkdir -p ~/.local/bin && mv files-proxy-$P ~/.local/bin/files-proxy`, and use `~/.local/bin/files-proxy` (full path) in the service files below.

On a Mac, if Gatekeeper refuses to run the downloaded file, run `xattr -d com.apple.quarantine <path to files-proxy>`.

## 3. Enroll the machine

Paste the command from step 1:

```sh
files-proxy enroll <CODE> --hub https://iamhero.dev
```

This writes the state file `~/.config/files-proxy/state.json` on Linux, or `~/Library/Application Support/files-proxy/state.json` on macOS. The file has mode 0600 and holds the machine's token, so keep it private. To enroll again (machine moved, reinstalled), take a new code from **New code** and run the same command; the old token stops working.

## 4. Put it behind HTTPS

Links must reach the machine over `https://`. files-proxy listens on `127.0.0.1:8099` and expects a web server in front. It answers only `/f/<link>` and `/v/<session>/<path>`; you can forward everything, or only those two prefixes.

**Caddy** (machine with a public IP and a domain pointing at it):

```
files.example.com {
	reverse_proxy 127.0.0.1:8099 {
		header_up X-Forwarded-For {client_ip}
		flush_interval -1
	}
}
```

Start files-proxy with `--trusted-proxies 127.0.0.1` so it believes the client IP that Caddy passes on.

**Cloudflare Tunnel** (behind NAT, no public IP, nothing to open on the router):

```sh
cloudflared tunnel login
cloudflared tunnel create files
cloudflared tunnel route dns files files.example.com
cat > ~/.cloudflared/config.yml <<'YML'
tunnel: files
credentials-file: /home/you/.cloudflared/<TUNNEL-ID>.json
ingress:
  - hostname: files.example.com
    service: http://127.0.0.1:8099
  - service: http_status:404
YML
cloudflared service install      # system service (sudo); without sudo run it as a LaunchAgent / user unit:
# cloudflared tunnel --config ~/.cloudflared/config.yml run
```

With a tunnel the client IP arrives in `Cf-Connecting-Ip`, so leave `--trusted-proxies` empty. Every request then comes from `127.0.0.1`, and the 2-hour viewing session is not tied to the viewer's network.

## 5. Run it as a service

Replace `/srv/files` with your folder and `files.example.com` with your host.

**Linux, systemd**: `/etc/systemd/system/files-proxy.service`

```ini
[Unit]
Description=files-proxy (iamhero vault files)
After=network-online.target
Wants=network-online.target

[Service]
User=you
ExecStart=/usr/local/bin/files-proxy serve --root /srv/files --public https://files.example.com --trusted-proxies 127.0.0.1
Restart=always
RestartSec=5
NoNewPrivileges=true
ProtectSystem=strict
ProtectHome=read-only
ReadWritePaths=/home/you/.config/files-proxy
PrivateTmp=true

[Install]
WantedBy=multi-user.target
```

```sh
sudo systemctl daemon-reload && sudo systemctl enable --now files-proxy
journalctl -u files-proxy -f
```

**macOS, launchd**: `~/Library/LaunchAgents/dev.iamhero.files-proxy.plist`

```xml
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
  <key>Label</key><string>dev.iamhero.files-proxy</string>
  <key>ProgramArguments</key><array>
    <string>/usr/local/bin/files-proxy</string><string>serve</string>
    <string>--root</string><string>/Users/you/Files</string>
    <string>--public</string><string>https://files.example.com</string>
  </array>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><true/>
  <key>StandardErrorPath</key><string>/tmp/files-proxy.log</string>
</dict></plist>
```

```sh
launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/dev.iamhero.files-proxy.plist
tail -f /tmp/files-proxy.log
```

**Docker compose** (folder mounted read-only, read-only container, non-root):

```yaml
services:
  files-proxy:
    build:
      context: .
      dockerfile_inline: |
        FROM gcr.io/distroless/static-debian12:nonroot
        COPY files-proxy-linux-amd64 /files-proxy
        ENTRYPOINT ["/files-proxy"]
    command: ["serve", "--root", "/vault", "--listen", ":8099", "--public", "https://files.example.com",
              "--state", "/state/state.json", "--trusted-proxies", "172.16.0.0/12"]
    read_only: true
    cap_drop: [ALL]
    security_opt: ["no-new-privileges:true"]
    ports: ["127.0.0.1:8099:8099"]
    volumes:
      - /srv/files:/vault:ro
      - ./state:/state
    restart: unless-stopped
```

Enroll once with the same image:
```sh
docker compose run --rm files-proxy enroll <CODE> --hub https://iamhero.dev --state /state/state.json
```

Make `./state` writable for uid 65532 (`sudo chown 65532 state`).

## 6. Check

- Profile → Vaults shows the machine **ONLINE** within a minute, with the number of files and the version.
- Add a link to a task, e.g. `vault:studio/notes/plan.md` (the vault name, then the path inside `--root`), and click it.
- Agents: `vault_link {"task_key":"HERO-12","ref":"vault:studio/notes/plan.md"}`, then `curl -sSL <url>`.

If the machine is off, clicking the link says **"vault studio is offline, last seen N min ago"** instead of failing silently.

## 7. Mirror a folder from a second machine (push)

For a laptop that cannot be reached from outside (a work machine, a travel
laptop): it **pushes** a folder to the machine that runs files-proxy, which
stays the only copy everybody reads. The laptop opens no port and serves
nothing; it only makes outbound HTTPS requests.

- **One way.** The laptop is the only writer. A change made on the host side
  is overwritten by the next pass; to edit a note, edit it on the laptop.
- **Only what you name.** Nothing is pushed unless you list folders with
  `--include`. Hidden files and folders, links, `.env*`, `.git` and files over
  50 MB never leave the laptop. Check that your employer or the data's owner
  allows these files to go to your own server before you list a folder.
- **Deletes are kept 14 days.** A file removed on the laptop is moved to
  `.trash/` inside its folder on the host and purged after 14 days.

On the host, start files-proxy with `--push` (or `FILES_PUSH=1`) and make a
one-time code (15 minutes, works once) for a folder name inside the vault:

```sh
files-proxy serve --root /srv/files --public https://files.example.com --push
files-proxy push-grant --as work
```

On the laptop, pair once, then run it:

```sh
files-proxy push enroll <CODE> --to https://files.example.com
files-proxy push run --dir ~/docs --include reports --include notes/work
```

The files land in `<root>/work/reports/...`, so a task link is
`vault:studio/work/reports/summary.md`. `push run` keeps watching: a change is
sent after two quiet seconds, and a full pass runs every 10 minutes (the laptop
may sleep and miss events). If the host is down or the laptop is offline it
retries with growing waits and catches up by itself.

On a Mac, `files-proxy push install --dir ~/docs --include reports` keeps it
running as a launchd agent (log next to the state file); `push uninstall`
stops it. On Linux use a systemd unit or cron with `push run --once`.

To cut a laptop off, run `files-proxy push-revoke --as work` on the host: its
token stops working at once and the files already there stay.

## Update

An **UPDATE** chip on Profile → Vaults means the machine runs an older files-proxy than iamhero offers. Download again (step 2), replace `/usr/local/bin/files-proxy` and restart the service: `sudo systemctl restart files-proxy`, `launchctl kickstart -k gui/$(id -u)/dev.iamhero.files-proxy`, or `docker compose up -d --build`. The state file is kept; there is no need to enroll again.
