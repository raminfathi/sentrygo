
# SentryGo 🛡️

A lightweight, self-hosted smart home security and NVR system written in Go — tailored for Hikvision IP cameras (tested on **DS-2CD1323G2-LIU** Smart Hybrid Light) and **Manjaro / Arch Linux** servers, with full **Telegram**, **Bale (Iranian Messenger)**, **FarazSMS / IranPayamak**, and **Real-Time Web Dashboard** integration.

---
## 📸 Screenshots

### Web Dashboard (Live View, Light Control & Health Bar)
![SentryGo Live Dashboard](screenshots/dashboard-live.png)

### Archive & Night Sound Playback
![SentryGo Archive](screenshots/dashboard-archive.png)

### System Settings
![SentryGo Settings](screenshots/dashboard-settings.png)

### Telegram & Bale Bot Controls
<table>
  <tr>
    <td align="center"><b>Telegram Bot</b></td>
    <td align="center"><b>Bale Bot</b></td>
  </tr>
  <tr>
    <td><img src="screenshots/telegram-menu.png" width="320" alt="Telegram Control Panel" /></td>
    <td><img src="screenshots/bale-menu.png" width="320" alt="Bale Control Panel" /></td>
  </tr>
</table>
## ✨ Key Features

### 🎥 Recording, Audio & Camera Control
- **24/7 Continuous Recording with Audio:** Segments RTSP streams into 15-minute `.mkv` clips (video stream copy + `AAC` audio transcoding from G.711 camera mic) with graceful FFmpeg shutdown (`q`) to prevent corrupt files.
- **Hikvision ISAPI Real-Time Detection:** Connects directly to `/ISAPI/Event/notification/alertStream` for instant Human Detection with **auto-reconnect** and a **60-second offline watchdog alert**.
- **Smart Hybrid Light Control (`-LIU` Cameras):** Switch between **Smart Hybrid (`eventIntelligence`)**, **Forced White Light 100% (`colorVuWhiteLight`)**, **IR Only (`irLight`)**, and **Lights Off (`close`)** directly from Telegram, Bale, or the Web Dashboard.
- **AI Face Detection (Pigo):** Fast downscaled face verification on intrusion snapshots.
- **Silent Detection:** When disarmed, captures high-speed ISAPI burst snapshots into daily folders without triggering alarms.

### 🌙 Night Intelligence & Sound Monitoring
- **Night Guard & Home Presence Detection:** During configured night hours (e.g., `00:00–06:00`), checks if family phones are connected to home Wi-Fi (`ping` + Linux ARP `ip neigh`).
  - If nobody is home → triggers **immediate full intrusion alert**.
  - If home or uncertain → sends an interactive photo prompt to Telegram/Bale (*"Are you home?"*) and **auto-escalates** to full alarm if unanswered within the configured timeout.
- **Night Loud Sound Monitor (`< 1% CPU`):** Connects audio-only (`-vn`) during night hours (e.g., `01:00–06:00`), computes real-time RMS dBFS levels, and upon detecting loud noises (glass break, bang, shouting), saves an `.mp3` clip + snapshot and sends both to Telegram & Bale.

### 🚨 Multi-Channel Alerts & Host Siren
- **Telegram & Bale Bots:** Resilient HTTP timeouts, SOCKS5/HTTP proxy support, per-chat delivery with bounded retries, instant snapshots, 15s video+audio clips, and cross-platform status synchronization.
- **FarazSMS / IranPayamak:** Fast pattern SMS with automatic fallback to standard SMS and configurable cooldown.
- **Host Speaker Siren (Manjaro Linux):** Plays a custom `assets/alarm.mp3` (or built-in synthesized `ffplay` siren) over PipeWire/PulseAudio with instant remote Stop controls and a 5-minute safety cutoff.
- **Customizable Startup Notifications & Power Outage Report:** Toggle startup SMS/Bot messages and edit startup text directly from Telegram, Bale, or Web UI. Tracks heartbeats to report exact power-outage durations on recovery.

### 💾 Unified Storage & Reliability
- **Single Configurable Storage Path (`RECORDING_PATH`):** All media is cleanly organized under one root directory:
  ```text
  <RECORDING_PATH>/
    ├── records/            # 24/7 continuous .mkv recordings
    ├── manual/             # Manual snapshots & video clips from Web UI
    ├── silent/YYYY-MM-DD/  # Daily Silent Detection burst photos
    └── sounds/             # Night loud sound .mp3 recordings
  ```
- **Auto-Cleanup & Emergency Disk Quota:** Deletes files older than `RETENTION_DAYS` and automatically frees oldest `.mkv` recordings (with Telegram/Bale warning) if free disk space drops below `MIN_FREE_DISK_GB`.
- **Persistent State:** Preserves `Armed/Disarmed` state across restarts and power cuts (`data/state.json`).

### 🌐 Modern Web Dashboard
- **Live Health Bar:** Real-time status of Camera ISAPI, Telegram, Bale, Night Guard/Home Presence, CPU Temperature, RAM Usage, Sound Monitor dB, and Disk Space.
- **Low-Latency Live View:** Uses Hikvision Sub-Stream (`102`) by default (with one-click Main-Stream HD toggle), auto-stops FFmpeg when switching/hiding tabs, fullscreen mode, snapshot, variable-length video recording, alarm controls, and 4-mode camera light controls.
- **5-Category Archive & Playback:** Browse `All`, `Manual`, `Silent`, `Night Sounds` (built-in audio player), and `24/7 Recordings` with date filtering, image lightbox, download, and delete.
- **Full `.env` Settings Manager & Live Logs:** Edit all configurations safely with test buttons (SMS / Bots), live log viewer, and remote App Restart / Host Reboot.

---

## 🤖 Bot Commands & Controls (Telegram & Bale)

| Action | Description |
|---|---|
| `/start`, `/menu`, `منو` | Open the interactive control panel |
| `/sysinfo` | Full server health report (CPU temp, RAM, Disk, Uptime, Camera, Wi-Fi Presence) |
| `/setpattern <code>` | Update SMS alert pattern code remotely |
| `/setstartupmsg <text>` | Customize startup notification text remotely |
| **Control Menu Buttons** | Arm / Disarm, Instant Photo, 15s Video+Audio, Camera Light Control (4 modes), Server Status, Start/Stop Siren, Quick Settings (Startup SMS/Bot/Silent toggles), Remote App Restart & Host Reboot (2-step confirmation) |

---

## 📋 Prerequisites

- **Go** `1.22+`
- **FFmpeg** (including `ffplay` for host audio siren — on Manjaro: `sudo pacman -S ffmpeg`)
- A Hikvision IP camera supporting RTSP & ISAPI (e.g., `DS-2CD1323G2-LIU`)

---

## 🚀 Quick Start

1. **Clone & configure:**
   ```bash
   git clone https://github.com/raminfathi/sentrygo.git
   cd sentrygo
   cp .env.example .env
   ```
   Edit `.env` with your camera IP/credentials, bot tokens, chat IDs, SMS credentials, and storage path.

2. **Build & run:**
   ```bash
   go mod tidy
   go run cmd/api/main.go
   ```
   Open the Web Dashboard at **`http://localhost:8080`**.

---

## 🐧 Deploying on Manjaro Linux (`systemd`)

1. **Build Linux binary:**
   ```bash
   GOOS=linux GOARCH=amd64 go build -o bin/sentrygo_linux ./cmd/api/main.go
   ```
2. **Install user service** (allows PipeWire/PulseAudio speaker siren access):
   Copy `sentrygo.service` to `~/.config/systemd/user/sentrygo.service`, update the path, then run:
   ```bash
   systemctl --user daemon-reload
   systemctl --user enable --now sentrygo.service
   sudo loginctl enable-linger $USER
   ```
3. **(Optional) Allow remote PC reboot without password:**
   ```bash
   echo "$USER ALL=(ALL) NOPASSWD: /usr/bin/systemctl reboot" | sudo tee /etc/sudoers.d/sentrygo-reboot
   sudo chmod 0440 /etc/sudoers.d/sentrygo-reboot
   ```
### 🔄 Remote App Restart & System Reboot Setup (Manjaro / Linux)

SentryGo includes two-step confirmed remote controls (available in **Telegram**, **Bale**, and the **Web Dashboard**) to recover the system remotely:

- **Restart App (`🔄 ری‌استارت برنامه`):** Gracefully stops active alarms and finalizes the current `.mkv` recording segment before exiting. `systemd` (`Restart=always`) automatically restarts SentryGo within 3 seconds.
- **Reboot PC (`💻 ری‌استارت کامپیوتر`):** Gracefully stops recording and runs `systemctl reboot` to reboot the Manjaro host machine.

Because SentryGo runs as a non-root user service, grant passwordless permission **only** for `/usr/bin/systemctl reboot` so remote rebooting works reliably even when no desktop session is logged in (replace `YOUR_USER` with your Manjaro username):

```bash
echo "YOUR_USER ALL=(ALL) NOPASSWD: /usr/bin/systemctl reboot" | sudo tee /etc/sudoers.d/sentrygo-reboot
sudo chmod 0440 /etc/sudoers.d/sentrygo-reboot
```

**Verify the rule is valid:**
```bash
sudo visudo -cf /etc/sudoers.d/sentrygo-reboot
```

> **Note:** To revoke this permission at any time, simply delete the file:
> ```bash
> sudo rm /etc/sudoers.d/sentrygo-reboot
> ```
---


## 🐳 Docker Deployment

```bash
docker compose up -d --build
```
> Uses `network_mode: host` so the container can access local LAN cameras, Wi-Fi ARP presence detection, and local SOCKS5 proxies (`127.0.0.1:2080`).

---

## 🔒 Security Notes

- Always keep `.env`, `archive/`, `data/`, and `snapshots/` in `.gitignore`.
- Change default `DASHBOARD_USER` and `DASHBOARD_PASS` before use.
- Do not expose port `8080` directly to the public internet without a HTTPS reverse proxy (Nginx / Caddy / Cloudflare Tunnel).

## 📄 License

[MIT](https://choosealicense.com/licenses/mit/)
```